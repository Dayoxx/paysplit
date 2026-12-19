package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dayoxx/paysplit/internal/kyc"
	"github.com/dayoxx/paysplit/internal/ledger"
	"github.com/dayoxx/paysplit/internal/money"
	"github.com/dayoxx/paysplit/internal/split"
)

// Nigeria has no daylight saving, so a fixed offset is enough.
var lagos = time.FixedZone("WAT", 60*60)

const maxPayIn = 10_000_000_000 // ₦100,000,000.00 in kobo

type transferView struct {
	Name, Label, BadgeClass, Reason string
	Amount                          int64
}

type runView struct {
	ID                               int64
	Date, Trigger, Label, BadgeClass string
	Total                            int64
	Transfers                        []transferView
	HasPending                       bool
}

type notificationView struct {
	Title, Body, When string
	Unread            bool
}

type dashboardView struct {
	KYC                 kyc.Record
	Collection, Savings int64
	NextPayDate, Today  string
	Runs                []runView
	Notifications       []notificationView
	UnreadCount         int
	Notice              string
}

// Fixed messages only: nothing from the URL is ever shown on the page.
var dashNotices = map[string]string{
	"payin":    "Pay-in received. See the split below.",
	"split":    "Split finished. See the details below.",
	"retry":    "Pending transfers checked. See the latest status below.",
	"verified": "Liveness check passed (sandbox).",
	"read":     "Notifications marked as read.",
	"deferred": "Pay-in received. It will be split on your pay date.",
}

func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	a.renderDashboard(w, r, http.StatusOK, Page{}, dashNotices[r.URL.Query().Get("msg")])
}

func (a *App) renderDashboard(w http.ResponseWriter, r *http.Request, status int, page Page, notice string) {
	u := userFrom(r)
	ctx := r.Context()
	fail := func(what string, err error) {
		log.Printf("dashboard %s: %v", what, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}

	rec, err := a.KYC.Get(ctx, u.ID)
	if err != nil {
		fail("kyc", err)
		return
	}
	collectionID, savingsID, err := a.accountIDs(ctx, u.ID)
	if err != nil {
		fail("accounts", err)
		return
	}
	collection, err := ledger.Balance(ctx, a.DB, collectionID)
	if err != nil {
		fail("collection balance", err)
		return
	}
	savings, err := ledger.Balance(ctx, a.DB, savingsID)
	if err != nil {
		fail("savings balance", err)
		return
	}
	var payDay int
	if err := a.DB.QueryRowContext(ctx, `SELECT pay_day FROM users WHERE id = $1`, u.ID).Scan(&payDay); err != nil {
		fail("pay day", err)
		return
	}
	runs, err := a.recentRuns(ctx, u.ID)
	if err != nil {
		fail("runs", err)
		return
	}
	notes, unread, err := a.recentNotifications(ctx, u.ID)
	if err != nil {
		fail("notifications", err)
		return
	}

	now := time.Now().In(lagos)
	page.Title = "Dashboard"
	page.User = &u
	page.Active = "dashboard"
	page.Data = dashboardView{
		KYC: rec, Collection: collection, Savings: savings,
		NextPayDate: nextPayDate(now, payDay).Format("2 Jan 2006"),
		Today:       now.Format("2006-01-02"),
		Runs:        runs, Notifications: notes, UnreadCount: unread, Notice: notice,
	}
	a.Render.Render(w, status, "dashboard.html", page)
}

// ---------- actions ----------

// simulatePayIn pretends a salary arrived: it credits the collection account,
// then runs the split for that pay date. Only available in simulated mode.
func (a *App) simulatePayIn(w http.ResponseWriter, r *http.Request) {
	if !a.Simulated {
		http.NotFound(w, r)
		return
	}
	if !a.parseForm(w, r) {
		return
	}
	u := userFrom(r)
	ctx := r.Context()
	amountIn, dateIn := r.PostFormValue("amount"), r.PostFormValue("date")
	page := Page{Form: map[string]string{"amount": amountIn, "date": dateIn}}
	fail := func(status int, msg string) {
		page.Error = msg
		a.renderDashboard(w, r, status, page, "")
	}

	amount, err := money.ParseNaira(amountIn)
	if err != nil || amount <= 0 || amount > maxPayIn {
		fail(http.StatusUnprocessableEntity, "Enter a pay-in between ₦1 and ₦100,000,000, for example 600000.")
		return
	}
	date, ok := parseCycleDate(dateIn)
	if !ok {
		fail(http.StatusUnprocessableEntity, "Enter a valid pay date.")
		return
	}

	// Friendly pre-check. The UNIQUE constraint on split_runs is the real guard.
	var exists bool
	if err := a.DB.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM split_runs WHERE user_id = $1 AND cycle_date = $2)`, u.ID, date).Scan(&exists); err != nil {
		log.Printf("pay-in precheck: %v", err)
		fail(http.StatusInternalServerError, "Something went wrong. Please try again.")
		return
	}
	if exists {
		fail(http.StatusConflict, "A split has already run for that date. Choose another date.")
		return
	}

	collectionID, _, err := a.accountIDs(ctx, u.ID)
	if err != nil {
		log.Printf("pay-in accounts: %v", err)
		fail(http.StatusInternalServerError, "Something went wrong. Please try again.")
		return
	}
	ref, err := randomRef("payin")
	if err == nil {
		err = ledger.Add(ctx, a.DB, collectionID, amount, "pay_in", ref)
	}
	if err != nil {
		log.Printf("pay-in credit: %v", err)
		fail(http.StatusInternalServerError, "Something went wrong. Please try again.")
		return
	}

	if _, err := a.Runner.Run(ctx, u.ID, date, amount, "pay_in"); err != nil {
		status, msg := runErrorMessage(err)
		fail(status, "Your pay-in was added to your collection balance, but the split did not run. "+msg)
		return
	}
	http.Redirect(w, r, "/dashboard?msg=payin", http.StatusSeeOther)

	if _, err := a.Runner.Run(ctx, u.ID, date, amount, "pay_in"); err != nil {
		status, msg := runErrorMessage(err)
		fail(status, "Your pay-in was added to your collection balance, but the split did not run. "+msg)
		return
	}
	a.flushEmails(r.Context())
	http.Redirect(w, r, "/dashboard?msg=payin", http.StatusSeeOther)
}

// runSplit splits the pay-ins that have not been split yet, using today as the pay date.
func (a *App) runSplit(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	u := userFrom(r)
	ctx := r.Context()
	fail := func(status int, msg string) {
		a.renderDashboard(w, r, status, Page{Error: msg}, "")
	}

	total, err := a.Runner.UnsplitPayIns(ctx, u.ID)
	if err != nil {
		log.Printf("run split pay-ins: %v", err)
		fail(http.StatusInternalServerError, "Something went wrong. Please try again.")
		return
	}
	if total <= 0 {
		fail(http.StatusUnprocessableEntity, "There is no new pay-in to split. Money that was already split is not split again.")
		return
	}

	n := time.Now().In(lagos)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)

	if r.PostFormValue("defer") == "1" { // keep the money for the scheduled split
		http.Redirect(w, r, "/dashboard?msg=deferred", http.StatusSeeOther)
		return
	}

	if _, err := a.Runner.Run(ctx, u.ID, today, total, "manual"); err != nil {
		status, msg := runErrorMessage(err)
		fail(status, msg)
		return
	}
	http.Redirect(w, r, "/dashboard?msg=split", http.StatusSeeOther)

	if _, err := a.Runner.Run(ctx, u.ID, today, total, "manual"); err != nil {
		status, msg := runErrorMessage(err)
		fail(status, msg)
		return
	}
	a.flushEmails(r.Context())
	http.Redirect(w, r, "/dashboard?msg=split", http.StatusSeeOther)
}

// retrySplit re-checks the pending transfers of one of the user's own runs.
func (a *App) retrySplit(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var owns bool
	if err := a.DB.QueryRowContext(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM split_runs WHERE id = $1 AND user_id = $2)`, id, userFrom(r).ID).Scan(&owns); err != nil {
		log.Printf("retry ownership: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !owns { // also what someone else's run looks like
		http.NotFound(w, r)
		return
	}
	if _, err := a.Runner.Retry(r.Context(), id); err != nil {
		log.Printf("retry split: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dashboard?msg=retry", http.StatusSeeOther)

	if _, err := a.Runner.Retry(r.Context(), id); err != nil {
		log.Printf("retry split: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	a.flushEmails(r.Context())
	http.Redirect(w, r, "/dashboard?msg=retry", http.StatusSeeOther)
}

// sandboxLiveness stands in for the face check, only in simulated mode and only
// for users whose BVN check already passed.
func (a *App) sandboxLiveness(w http.ResponseWriter, r *http.Request) {
	if !a.Simulated {
		http.NotFound(w, r)
		return
	}
	res, err := a.DB.ExecContext(r.Context(),
		`UPDATE kyc SET status = 'verified', verified_at = now(), updated_at = now()
		 WHERE user_id = $1 AND status = 'pending'`, userFrom(r).ID)
	if err != nil {
		log.Printf("sandbox liveness: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Redirect(w, r, "/kyc", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/dashboard?msg=verified", http.StatusSeeOther)
}

func (a *App) markNotificationsRead(w http.ResponseWriter, r *http.Request) {
	if _, err := a.DB.ExecContext(r.Context(),
		`UPDATE notifications SET read_at = now() WHERE user_id = $1 AND read_at IS NULL`, userFrom(r).ID); err != nil {
		log.Printf("mark read: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dashboard?msg=read", http.StatusSeeOther)
}

// ---------- queries ----------

func (a *App) accountIDs(ctx context.Context, userID int64) (collection, savings int64, err error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT id, type FROM accounts WHERE user_id = $1`, userID)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return 0, 0, err
		}
		switch kind {
		case "collection":
			collection = id
		case "savings":
			savings = id
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if collection == 0 || savings == 0 {
		return 0, 0, errors.New("user is missing an account")
	}
	return collection, savings, nil
}

func (a *App) recentRuns(ctx context.Context, userID int64) ([]runView, error) {
	rows, err := a.DB.QueryContext(ctx,
		`SELECT id, cycle_date, triggered_by, total_amount, status
		 FROM split_runs WHERE user_id = $1 ORDER BY id DESC LIMIT 5`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var runs []runView
	index := map[int64]int{}
	for rows.Next() {
		var v runView
		var date time.Time
		var status string
		if err := rows.Scan(&v.ID, &date, &v.Trigger, &v.Total, &status); err != nil {
			return nil, err
		}
		v.Date = date.Format("2 Jan 2006")
		v.Trigger = map[string]string{"auto": "Scheduled", "manual": "Manual", "pay_in": "Pay-in"}[v.Trigger]
		v.Label, v.BadgeClass = statusStyle(status)
		index[v.ID] = len(runs)
		runs = append(runs, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(runs) == 0 {
		return nil, nil
	}

	trows, err := a.DB.QueryContext(ctx,
		`SELECT t.split_run_id, t.destination, COALESCE(b.name, ''), t.amount, t.status, COALESCE(t.failure_reason, '')
		 FROM transfers t
		 LEFT JOIN beneficiaries b ON b.id = t.beneficiary_id
		 WHERE t.split_run_id IN (SELECT id FROM split_runs WHERE user_id = $1 ORDER BY id DESC LIMIT 5)
		 ORDER BY t.id`, userID)
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var runID int64
		var t transferView
		var destination, status string
		if err := trows.Scan(&runID, &destination, &t.Name, &t.Amount, &status, &t.Reason); err != nil {
			return nil, err
		}
		if destination == "savings" {
			t.Name = "Savings wallet"
		}
		t.Label, t.BadgeClass = statusStyle(status)
		i, ok := index[runID]
		if !ok {
			continue
		}
		runs[i].Transfers = append(runs[i].Transfers, t)
		if status == "pending" {
			runs[i].HasPending = true
		}
	}
	return runs, trows.Err()
}

func (a *App) recentNotifications(ctx context.Context, userID int64) ([]notificationView, int, error) {
	rows, err := a.DB.QueryContext(ctx,
		`SELECT title, body, created_at, read_at IS NULL
		 FROM notifications WHERE user_id = $1 ORDER BY id DESC LIMIT 5`, userID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []notificationView
	for rows.Next() {
		var n notificationView
		var created time.Time
		if err := rows.Scan(&n.Title, &n.Body, &created, &n.Unread); err != nil {
			return nil, 0, err
		}
		n.When = created.In(lagos).Format("2 Jan, 15:04")
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()

	var unread int
	err = a.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, userID).Scan(&unread)
	return out, unread, err
}

// ---------- helpers ----------

func statusStyle(status string) (label, class string) {
	switch status {
	case "completed":
		return "Completed", "badge-success"
	case "success":
		return "Sent", "badge-success"
	case "partial":
		return "Partly completed", "badge-warning"
	case "running":
		return "In progress", "badge-warning"
	case "pending":
		return "Pending", "badge-warning"
	case "failed":
		return "Failed", "badge-danger"
	}
	return status, ""
}

// runErrorMessage turns a split error into a status code and a message for the user.
func runErrorMessage(err error) (int, string) {
	switch {
	case errors.Is(err, split.ErrAlreadyRan):
		return http.StatusConflict, "A split has already run for that date."
	case errors.Is(err, split.ErrNoRules):
		return http.StatusUnprocessableEntity, "Add at least one split rule first."
	case errors.Is(err, split.ErrKYCRequired):
		return http.StatusForbidden, "Please verify your identity first."
	case errors.Is(err, split.ErrOverAllocate), errors.Is(err, ledger.ErrInsufficientFunds):
		return http.StatusUnprocessableEntity, "Your rules need more money than this. Lower a fixed amount or add funds."
	case errors.Is(err, split.ErrInvalidRule), errors.Is(err, split.ErrInvalidTotal):
		return http.StatusUnprocessableEntity, "Your rules or the amount are not valid. Check the split rules page."
	}
	log.Printf("run split: %v", err)
	return http.StatusInternalServerError, "Something went wrong. Please try again."
}

// nextPayDate is the next date on or after today that falls on the pay day.
func nextPayDate(now time.Time, payDay int) time.Time {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, lagos)
	candidate := time.Date(now.Year(), now.Month(), payDay, 0, 0, 0, 0, lagos)
	if candidate.Before(today) {
		candidate = time.Date(now.Year(), now.Month()+1, payDay, 0, 0, 0, 0, lagos)
	}
	return candidate
}

// parseCycleDate accepts a date within about a year of today.
func parseCycleDate(s string) (time.Time, bool) {
	d, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, false
	}
	now := time.Now()
	if d.Before(now.AddDate(-1, 0, -7)) || d.After(now.AddDate(1, 0, 7)) {
		return time.Time{}, false
	}
	return d, true
}

func randomRef(prefix string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "-" + hex.EncodeToString(b), nil
}
