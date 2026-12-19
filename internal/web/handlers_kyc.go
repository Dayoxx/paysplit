package web

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/dayoxx/paysplit/internal/kyc"
)

func (a *App) showKYC(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	first, last := splitName(u.FullName)
	page := Page{
		Title: "Verify your identity",
		User:  &u,
		Form:  map[string]string{"first_name": first, "last_name": last},
	}
	if r.URL.Query().Get("needed") == "1" {
		page.Error = "Please verify your identity before sending money."
	}
	a.renderKYC(w, r, http.StatusOK, page)
}

func (a *App) submitKYC(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	u := userFrom(r)
	first, last, dob := r.PostFormValue("first_name"), r.PostFormValue("last_name"), r.PostFormValue("dob")
	page := Page{
		Title: "Verify your identity",
		User:  &u,
		Form:  map[string]string{"first_name": first, "last_name": last, "dob": dob}, // the BVN is never put back
	}

	// The BVN is never logged.
	err := a.KYC.SubmitID(r.Context(), u.ID, r.PostFormValue("id_number"), first, last, dob)

	var ve kyc.ValidationError
	switch {
	case errors.As(err, &ve):
		page.Error = ve.Msg
		a.renderKYC(w, r, http.StatusUnprocessableEntity, page)
	case errors.Is(err, kyc.ErrAlreadyVerified):
		http.Redirect(w, r, "/kyc", http.StatusSeeOther)
	case errors.Is(err, kyc.ErrNotConfigured):
		page.Error = "Identity verification is not available right now. Please try again later."
		a.renderKYC(w, r, http.StatusServiceUnavailable, page)
	case err != nil:
		log.Printf("kyc submit: %v", err)
		page.Error = "We could not get a clear answer from the verification service. Please try again."
		a.renderKYC(w, r, http.StatusBadGateway, page)
	default:
		http.Redirect(w, r, "/kyc", http.StatusSeeOther) // the page shows the new status
	}
}

func (a *App) renderKYC(w http.ResponseWriter, r *http.Request, status int, page Page) {
	rec, err := a.KYC.Get(r.Context(), page.User.ID)
	if err != nil {
		log.Printf("kyc get: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	page.Data = rec
	a.Render.Render(w, status, "kyc.html", page)
}

// splitName guesses a first and last name to prefill the form.
func splitName(full string) (first, last string) {
	parts := strings.Fields(full)
	switch len(parts) {
	case 0:
		return "", ""
	case 1:
		return parts[0], ""
	}
	return parts[0], parts[len(parts)-1]
}
