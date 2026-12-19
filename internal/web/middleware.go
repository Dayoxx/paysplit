package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/dayoxx/paysplit/internal/auth"
	"github.com/dayoxx/paysplit/internal/kyc"
)

type userKey struct{}

// RequireLogin sends visitors without a valid session to the login page and
// puts the logged-in user into the request for the handler to use.
func (a *App) RequireLogin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		u, err := a.Auth.UserFromToken(r.Context(), c.Value)
		if errors.Is(err, auth.ErrNoSession) {
			a.clearCookie(w)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if err != nil {
			log.Printf("session lookup: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

// userFrom returns the user RequireLogin stored in the request.
func userFrom(r *http.Request) auth.User {
	u, _ := r.Context().Value(userKey{}).(auth.User)
	return u
}

// CSRF stops other websites from submitting forms to us on a logged-in
// user's behalf. Browsers label every cross-site request, so we refuse
// state-changing requests that are not from our own site. Together with the
// SameSite cookie this needs no hidden tokens in the forms.
func (a *App) CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
				http.Error(w, "cross-site request refused", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// requireKYC sends users who are not yet verified to the verification page.
// Use it inside RequireLogin on every route that sends money.
func (a *App) requireKYC(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec, err := a.KYC.Get(r.Context(), userFrom(r).ID)
		if err != nil {
			log.Printf("kyc check: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if rec.Status != kyc.StatusVerified {
			http.Redirect(w, r, "/kyc?needed=1", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}
