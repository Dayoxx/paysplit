package web

import (
	"errors"
	"log"
	"net/http"

	"github.com/dayoxx/paysplit/internal/auth"
)

const sessionCookie = "session"

func (a *App) showSignup(w http.ResponseWriter, r *http.Request) {
	a.Render.Render(w, http.StatusOK, "signup.html", Page{Title: "Sign up"})
}

func (a *App) signup(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	name, email, password := r.PostFormValue("full_name"), r.PostFormValue("email"), r.PostFormValue("password")
	page := Page{Title: "Sign up", Form: map[string]string{"full_name": name, "email": email}}

	user, err := a.Auth.Signup(r.Context(), email, password, name)

	var ve auth.ValidationError
	switch {
	case errors.As(err, &ve):
		page.Error = ve.Msg
		a.Render.Render(w, http.StatusUnprocessableEntity, "signup.html", page)
	case errors.Is(err, auth.ErrEmailTaken):
		page.Error = "An account with this email already exists. Try logging in Again."
		a.Render.Render(w, http.StatusConflict, "signup.html", page)
	case err != nil:
		log.Printf("signup: %v", err)
		page.Error = "Something went wrong, Please try again."
		a.Render.Render(w, http.StatusInternalServerError, "signup.html", page)
	default:
		if err := a.startSession(w, r, user.ID); err != nil {
			log.Printf("start session: %v", err)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
	}
}

func (a *App) showLogin(w http.ResponseWriter, r *http.Request) {
	page := Page{Title: "Log in"}
	if r.URL.Query().Get("msg") == "reset" {
		page.Notice = "Your password was changed. Log in with the new one."
	}
	a.Render.Render(w, http.StatusOK, "login.html", page)
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	email, password := r.PostFormValue("email"), r.PostFormValue("password")
	page := Page{Title: "Log in", Form: map[string]string{"email": email}}

	user, err := a.Auth.Login(r.Context(), email, password)
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		page.Error = "Invalid email or password."
		a.Render.Render(w, http.StatusUnauthorized, "login.html", page)
	case err != nil:
		log.Printf("login: %v", err)
		page.Error = "Something went wrong. Please try again."
		a.Render.Render(w, http.StatusInternalServerError, "login.html", page)
	default:
		if err := a.startSession(w, r, user.ID); err != nil {
			log.Printf("start session: %v", err)
			page.Error = "Something went wrong. Please try again."
			a.Render.Render(w, http.StatusInternalServerError, "login.html", page)
			return
		}
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
	}
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := a.Auth.DeleteSession(r.Context(), c.Value); err != nil {
			log.Printf("logout: %v", err)
		}
	}
	a.clearCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// parseForm limits the request size and parses the form. It writes the error itself.
func (a *App) parseForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
}

func (a *App) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, expires, err := a.Auth.CreateSession(r.Context(), userID)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,                 // JavaScript cannot read it
		Secure:   a.SecureCookies,      // https only, in production
		SameSite: http.SameSiteLaxMode, // not sent with cross-site form posts
	})
	return nil
}

func (a *App) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: a.SecureCookies, SameSite: http.SameSiteLaxMode,
	})
}
