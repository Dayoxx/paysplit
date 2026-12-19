package web

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/dayoxx/paysplit/internal/beneficiary"
)

type beneficiariesView struct {
	Items  []beneficiary.Beneficiary
	Notice string
}

// Fixed messages only: nothing from the URL is ever shown on the page.
var notices = map[string]string{
	"added":   "Beneficiary added.",
	"removed": "Beneficiary removed.",
}

func (a *App) showBeneficiaries(w http.ResponseWriter, r *http.Request) {
	a.renderBeneficiaries(w, r, http.StatusOK, Page{}, notices[r.URL.Query().Get("msg")])
}

func (a *App) addBeneficiary(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	u := userFrom(r)
	name, bank, acct := r.PostFormValue("name"), r.PostFormValue("bank_code"), r.PostFormValue("account_number")
	page := Page{Form: map[string]string{"name": name, "bank_code": bank, "account_number": acct}}

	_, err := a.Beneficiaries.Add(r.Context(), u.ID, name, bank, acct)

	var ve beneficiary.ValidationError
	switch {
	case errors.As(err, &ve):
		page.Error = ve.Msg
		a.renderBeneficiaries(w, r, http.StatusUnprocessableEntity, page, "")
	case errors.Is(err, beneficiary.ErrDuplicate):
		page.Error = "This account is already in your list."
		a.renderBeneficiaries(w, r, http.StatusConflict, page, "")
	case err != nil:
		log.Printf("add beneficiary: %v", err)
		page.Error = "Something went wrong. Please try again."
		a.renderBeneficiaries(w, r, http.StatusInternalServerError, page, "")
	default:
		http.Redirect(w, r, "/beneficiaries?msg=added", http.StatusSeeOther)
	}
}

func (a *App) archiveBeneficiary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	err = a.Beneficiaries.Archive(r.Context(), userFrom(r).ID, id)

	switch {
	case errors.Is(err, beneficiary.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, beneficiary.ErrInUse):
		a.renderBeneficiaries(w, r, http.StatusConflict,
			Page{Error: "A split rule still sends money to this person. Remove that rule first."}, "")
	case err != nil:
		log.Printf("archive beneficiary: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/beneficiaries?msg=removed", http.StatusSeeOther)
	}
}

func (a *App) renderBeneficiaries(w http.ResponseWriter, r *http.Request, status int, page Page, notice string) {
	u := userFrom(r)
	items, err := a.Beneficiaries.List(r.Context(), u.ID)
	if err != nil {
		log.Printf("list beneficiaries: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	page.Title = "Beneficiaries"
	page.User = &u
	page.Active = "beneficiaries"
	page.Data = beneficiariesView{Items: items, Notice: notice}
	a.Render.Render(w, status, "beneficiaries.html", page)
}
