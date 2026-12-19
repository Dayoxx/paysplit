package split

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dayoxx/paysplit/internal/ledger"
	"github.com/dayoxx/paysplit/internal/provider"
)

var (
	ErrAlreadyRan  = errors.New("this pay cycle has already run")
	ErrKYCRequired = errors.New("identity verification is required before sending money")
	ErrNoRules     = errors.New("no split rules are set up")
)

// Runner performs splits. A run has two phases:
//
//  1. Reserve (one database transaction): claim the pay cycle, calculate the split,
//     and record every ledger movement. Either all of it happens or none of it.
//  2. Deliver (outside the transaction): send each external transfer to the provider.
//     Failures here never lose money: a failed transfer is reversed in the ledger,
//     and an unclear one stays pending until it is reconciled.
type Runner struct {
	DB       *sql.DB
	Provider provider.Provider

	// RetryAfter is how long a transfer must sit untouched before it is attempted
	// again. It also stops two workers from sending the same transfer at once.
	// Keep it longer than the provider call's timeout. Use time.Minute in production.
	RetryAfter time.Duration
}

type Result struct {
	RunID    int64
	Status   string // running, completed, partial or failed
	Leftover int64  // kobo left in the collection account
}

// Run splits `total` kobo for one pay cycle. The caller decides the total: the
// pay-in amount for a pay-in, or the collection balance for a manual or scheduled run.
func (r *Runner) Run(ctx context.Context, userID int64, cycleDate time.Time, total int64, triggeredBy string) (Result, error) {
	if total <= 0 {
		return Result{}, ErrInvalidTotal
	}
	if err := r.requireKYC(ctx, userID); err != nil {
		return Result{}, err
	}

	runID, leftover, err := r.reserve(ctx, userID, cycleDate, total, triggeredBy)
	if err != nil {
		return Result{}, err
	}

	status, err := r.deliver(ctx, runID)
	return Result{RunID: runID, Status: status, Leftover: leftover}, err
}

// Retry re-attempts the pending transfers of a run. The caller must first
// check that the run belongs to the logged-in user.
func (r *Runner) Retry(ctx context.Context, runID int64) (string, error) {
	return r.deliver(ctx, runID)
}

func (r *Runner) requireKYC(ctx context.Context, userID int64) error {
	var status string
	err := r.DB.QueryRowContext(ctx, `SELECT status FROM kyc WHERE user_id = $1`, userID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status != "verified") {
		return ErrKYCRequired
	}
	return err
}

// ---------- Phase 1: reserve ----------

type ruleRow struct {
	ID            int64
	Destination   string
	BeneficiaryID sql.NullInt64
	Fixed         int64
	BasisPoints   int64
}

func (r *Runner) reserve(ctx context.Context, userID int64, cycleDate time.Time, total int64, triggeredBy string) (int64, int64, error) {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback() // does nothing once Commit has succeeded

	// Claim the cycle. The UNIQUE (user_id, cycle_date) constraint means only
	// one run can ever win, however many triggers fire at once.
	var runID int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO split_runs (user_id, cycle_date, triggered_by, total_amount)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (user_id, cycle_date) DO NOTHING
		 RETURNING id`,
		userID, cycleDate, triggeredBy, total).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrAlreadyRan
	}
	if err != nil {
		return 0, 0, err
	}

	collectionID, err := accountID(ctx, tx, userID, "collection")
	if err != nil {
		return 0, 0, err
	}
	savingsID, err := accountID(ctx, tx, userID, "savings")
	if err != nil {
		return 0, 0, err
	}

	rules, err := loadRules(ctx, tx, userID)
	if err != nil {
		return 0, 0, err
	}
	if len(rules) == 0 {
		return 0, 0, ErrNoRules
	}

	calcRules := make([]Rule, len(rules))
	byID := make(map[int64]ruleRow, len(rules))
	for i, rule := range rules {
		calcRules[i] = Rule{RuleID: rule.ID, Fixed: rule.Fixed, BasisPoints: rule.BasisPoints}
		byID[rule.ID] = rule
	}
	parts, leftover, err := Calculate(total, calcRules)
	if err != nil {
		return 0, 0, err
	}

	// Lock the collection account, then make sure it can cover the whole split.
	var locked int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM accounts WHERE id = $1 FOR UPDATE`, collectionID).Scan(&locked); err != nil {
		return 0, 0, err
	}
	balance, err := ledger.Balance(ctx, tx, collectionID)
	if err != nil {
		return 0, 0, err
	}
	if balance < total-leftover {
		return 0, 0, ledger.ErrInsufficientFunds
	}

	for _, part := range parts {
		if part.Amount == 0 {
			continue // a tiny percentage can round down to nothing
		}
		rule := byID[part.RuleID]
		ref := fmt.Sprintf("split-%d-rule-%d", runID, part.RuleID) // deterministic: same run + rule = same reference

		status := "pending"
		if rule.Destination == "savings" {
			// Internal move: instant, no provider involved.
			if err := ledger.Move(ctx, tx, collectionID, savingsID, part.Amount, "split_savings", ref); err != nil {
				return 0, 0, err
			}
			status = "success"
		} else {
			// External payment: the money leaves the collection account now (a hold),
			// so it cannot be spent twice. It is returned if the transfer fails.
			if err := ledger.Add(ctx, tx, collectionID, -part.Amount, "split_out", ref+":debit"); err != nil {
				return 0, 0, err
			}
		}

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO transfers (split_run_id, destination, beneficiary_id, amount, reference, status)
			 VALUES ($1, $2, $3, $4, $5, $6)`,
			runID, rule.Destination, rule.BeneficiaryID, part.Amount, ref, status); err != nil {
			return 0, 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return runID, leftover, nil
}

func accountID(ctx context.Context, q ledger.Querier, userID int64, kind string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx,
		`SELECT id FROM accounts WHERE user_id = $1 AND type = $2`, userID, kind).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("find %s account: %w", kind, err)
	}
	return id, nil
}

func loadRules(ctx context.Context, q ledger.Querier, userID int64) ([]ruleRow, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT r.id, r.destination, r.beneficiary_id, r.fixed_amount, r.basis_points, b.active
		 FROM rules r
		 LEFT JOIN beneficiaries b ON b.id = r.beneficiary_id
		 WHERE r.user_id = $1
		 ORDER BY r.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []ruleRow
	for rows.Next() {
		var rule ruleRow
		var active sql.NullBool
		if err := rows.Scan(&rule.ID, &rule.Destination, &rule.BeneficiaryID, &rule.Fixed, &rule.BasisPoints, &active); err != nil {
			return nil, err
		}
		if rule.Destination == "beneficiary" && !active.Bool {
			return nil, fmt.Errorf("rule %d points to an archived beneficiary", rule.ID)
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// ---------- Phase 2: deliver ----------

type pendingTransfer struct {
	ID, Amount, UserID, CollectionID  int64
	Reference, Name, BankCode, Number string
}

func (r *Runner) deliver(ctx context.Context, runID int64) (string, error) {
	rows, err := r.DB.QueryContext(ctx,
		`SELECT t.id, t.reference, t.amount, b.name, b.bank_code, b.account_number, sr.user_id, a.id
		 FROM transfers t
		 JOIN split_runs sr   ON sr.id = t.split_run_id
		 JOIN beneficiaries b ON b.id = t.beneficiary_id
		 JOIN accounts a      ON a.user_id = sr.user_id AND a.type = 'collection'
		 WHERE t.split_run_id = $1 AND t.status = 'pending'
		 ORDER BY t.id`, runID)
	if err != nil {
		return "", err
	}
	var todo []pendingTransfer
	for rows.Next() {
		var p pendingTransfer
		if err := rows.Scan(&p.ID, &p.Reference, &p.Amount, &p.Name, &p.BankCode, &p.Number, &p.UserID, &p.CollectionID); err != nil {
			rows.Close()
			return "", err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}

	for _, p := range todo {
		if err := r.sendOne(ctx, p); err != nil {
			return "", err
		}
	}
	return r.finalize(ctx, runID)
}

func (r *Runner) sendOne(ctx context.Context, p pendingTransfer) error {
	// Claim the transfer and count the attempt BEFORE calling the provider, so a
	// crash mid-call is remembered. If another worker holds it, or it is too soon
	// to retry, no row comes back and we skip it.
	var attempts int
	err := r.DB.QueryRowContext(ctx,
		`UPDATE transfers SET attempts = attempts + 1, updated_at = now()
		 WHERE id = $1 AND status = 'pending'
		   AND (attempts = 0 OR updated_at <= now() - make_interval(secs => $2))
		 RETURNING attempts`,
		p.ID, r.RetryAfter.Seconds()).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	var res provider.TransferResult
	if attempts > 1 {
		// An earlier attempt may have reached the provider even though we never saw
		// the answer. Ask first. Never resend blindly.
		res, err = r.Provider.GetTransfer(ctx, p.Reference)
		if errors.Is(err, provider.ErrNotFound) {
			res, err = provider.TransferResult{}, nil // it never arrived, safe to send
		}
	}
	if err == nil && res.Status == "" {
		res, err = r.Provider.Transfer(ctx, provider.TransferRequest{
			Reference:     p.Reference,
			Amount:        p.Amount,
			BankCode:      p.BankCode,
			AccountNumber: p.Number,
			AccountName:   p.Name,
		})
	}
	if err != nil {
		return nil // outcome unknown: leave it pending, Retry will reconcile
	}

	switch res.Status {
	case provider.StatusSuccess:
		_, err = r.DB.ExecContext(ctx,
			`UPDATE transfers SET status = 'success', provider_reference = $2, updated_at = now()
			 WHERE id = $1 AND status = 'pending'`, p.ID, res.ProviderReference)
		return err
	case provider.StatusFailed, provider.StatusReversed:
		return r.markFailed(ctx, p, res.FailureReason)
	default:
		return nil // the provider is still processing it
	}
}

// markFailed records the failure and returns the held money, in one transaction.
func (r *Runner) markFailed(ctx context.Context, p pendingTransfer, reason string) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`UPDATE transfers SET status = 'failed', failure_reason = $2, updated_at = now()
		 WHERE id = $1 AND status = 'pending'`, p.ID, reason)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // already handled
	}

	if err := ledger.Add(ctx, tx, p.CollectionID, p.Amount, "split_reversal", p.Reference+":reversal"); err != nil {
		return err
	}
	if err := notify(ctx, tx, p.UserID, "transfer_failed", "Transfer failed",
		fmt.Sprintf("%s to %s failed and was returned to your collection account. Reason: %s",
			formatNaira(p.Amount), p.Name, reason)); err != nil {
		return err
	}
	return tx.Commit()
}

// finalize sets the run's overall status once nothing is left pending.
func (r *Runner) finalize(ctx context.Context, runID int64) (string, error) {
	var userID int64
	var pending, success, failed int
	err := r.DB.QueryRowContext(ctx,
		`SELECT sr.user_id,
		        COUNT(*) FILTER (WHERE t.status = 'pending'),
		        COUNT(*) FILTER (WHERE t.status = 'success'),
		        COUNT(*) FILTER (WHERE t.status = 'failed')
		 FROM split_runs sr
		 LEFT JOIN transfers t ON t.split_run_id = sr.id
		 WHERE sr.id = $1
		 GROUP BY sr.user_id`, runID).Scan(&userID, &pending, &success, &failed)
	if err != nil {
		return "", err
	}

	status := "completed"
	switch {
	case pending > 0:
		return "running", nil
	case failed > 0 && success == 0:
		status = "failed"
	case failed > 0:
		status = "partial"
	}

	res, err := r.DB.ExecContext(ctx,
		`UPDATE split_runs SET status = $2 WHERE id = $1 AND status = 'running'`, runID, status)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 1 { // notify once, on the change
		title := map[string]string{
			"completed": "Split completed",
			"partial":   "Split partly completed",
			"failed":    "Split failed",
		}[status]
		body := fmt.Sprintf("%d transfer(s) succeeded and %d failed.", success, failed)
		if err := notify(ctx, r.DB, userID, "split_"+status, title, body); err != nil {
			return "", err
		}
	}
	return status, nil
}

// ---------- helpers ----------

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// notify writes an in-app notification. Email will be added when we build the notify package.
func notify(ctx context.Context, q execer, userID int64, kind, title, body string) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO notifications (user_id, kind, title, body) VALUES ($1, $2, $3, $4)`,
		userID, kind, title, body)
	return err
}

func formatNaira(kobo int64) string {
	return fmt.Sprintf("₦%d.%02d", kobo/100, kobo%100)
}
