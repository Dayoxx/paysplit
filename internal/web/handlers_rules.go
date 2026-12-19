package web

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/dayoxx/paysplit/internal/beneficiary"
	"github.com/dayoxx/paysplit/internal/money"
	"github.com/dayoxx/paysplit/internal/rules"
	"github.com/dayoxx/paysplit/internal/split"
)

type previewLine struct {
	Name   string
	Amount int64
}

type previewView struct {
	Total    int64
	Lines    []previewLine
	Leftover int64
	Error    string
}

type rulesView struct {
	Rules         []rules.Rule
	Beneficiaries []beneficiary.Beneficiary
	UsedBps       int64
	Preview       *previewView
	PreviewAmount string
	Notice        string
}

// Fixed messages only: nothing from the URL is ever shown on the page.
var ruleNotices = map[string]string{
	"added":   "Rule added.",
	"removed": "Rule removed.",
}

func (a *App) showRules(w http.ResponseWriter, r *http.Request) {
	a.renderRules(w, r, http.StatusOK, Page{}, ruleNotices[r.URL.Query().Get("msg")])
}

func (a *App) addRule(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	u := userFrom(r)
	dest, fixedIn, pctIn := r.PostFormValue("destination"), r.PostFormValue("fixed"), r.PostFormValue("percent")
	page := Page{Form: map[string]string{"destination": dest, "fixed": fixedIn, "percent": pctIn}}
	fail := func(status int, msg string) {
		page.Error = msg
		a.renderRules(w, r, status, page, "")
	}

	fixed, err := optional(fixedIn, money.ParseNaira)
	if err != nil {
		fail(http.StatusUnprocessableEntity, "Enter the fixed amount as a number, for example 100000 or 2500.50.")
		return
	}
	bps, err := optional(pctIn, money.ParsePercent)
	if err != nil {
		fail(http.StatusUnprocessableEntity, "Enter the percentage as a number, for example 10 or 12.5.")
		return
	}

	toSavings := dest == "savings"
	var beneficiaryID int64
	if !toSavings {
		if beneficiaryID, err = strconv.ParseInt(dest, 10, 64); err != nil {
			fail(http.StatusUnprocessableEntity, "Please choose where the money should go.")
			return
		}
	}

	err = a.Rules.Add(r.Context(), u.ID, toSavings, beneficiaryID, fixed, bps)

	var ve rules.ValidationError
	switch {
	case errors.As(err, &ve):
		fail(http.StatusUnprocessableEntity, ve.Msg)
	case errors.Is(err, rules.ErrOverAllocated):
		fail(http.StatusConflict, "Your percentages would add up to more than 100%. Lower this one or change another rule.")
	case err != nil:
		log.Printf("add rule: %v", err)
		fail(http.StatusInternalServerError, "Something went wrong. Please try again.")
	default:
		http.Redirect(w, r, "/rules?msg=added", http.StatusSeeOther)
	}
}

func (a *App) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch err := a.Rules.Delete(r.Context(), userFrom(r).ID, id); {
	case errors.Is(err, rules.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		log.Printf("delete rule: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/rules?msg=removed", http.StatusSeeOther)
	}
}

func (a *App) renderRules(w http.ResponseWriter, r *http.Request, status int, page Page, notice string) {
	u := userFrom(r)
	list, err := a.Rules.List(r.Context(), u.ID)
	if err != nil {
		log.Printf("list rules: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	bens, err := a.Beneficiaries.List(r.Context(), u.ID)
	if err != nil {
		log.Printf("list beneficiaries: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var used int64
	for _, x := range list {
		used += x.BasisPoints
	}
	amount := strings.TrimSpace(r.URL.Query().Get("preview"))

	page.Title = "Split rules"
	page.User = &u
	page.Active = "rules"
	page.Data = rulesView{
		Rules: list, Beneficiaries: bens, UsedBps: used,
		Preview: buildPreview(amount, list), PreviewAmount: amount, Notice: notice,
	}
	a.Render.Render(w, status, "rules.html", page)
}

// buildPreview runs the SAME calculation the real split uses, so what the
// user sees here is what will be sent.
func buildPreview(input string, list []rules.Rule) *previewView {
	if input == "" {
		return nil
	}
	total, err := money.ParseNaira(input)
	if err != nil || total <= 0 {
		return &previewView{Error: "Enter a pay-in amount, for example 600000."}
	}
	if len(list) == 0 {
		return &previewView{Error: "Add a rule first, then try an amount."}
	}
	calc := make([]split.Rule, len(list))
	for i, x := range list {
		calc[i] = split.Rule{RuleID: x.ID, Fixed: x.Fixed, BasisPoints: x.BasisPoints}
	}
	parts, leftover, err := split.Calculate(total, calc)
	if err != nil {
		return &previewView{Error: "These rules need more money than that pay-in."}
	}
	view := &previewView{Total: total, Leftover: leftover}
	for i, p := range parts { // parts come back in the same order as the rules
		view.Lines = append(view.Lines, previewLine{Name: list[i].Name, Amount: p.Amount})
	}
	return view
}

// optional parses a form value, treating a blank one as zero.
func optional(s string, parse func(string) (int64, error)) (int64, error) {
	if strings.TrimSpace(s) == "" {
		return 0, nil
	}
	return parse(s)
}
