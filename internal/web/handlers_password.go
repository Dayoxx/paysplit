package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/dayoxx/paysplit/internal/auth"
)

type resetView struct {
	Token string
	Valid bool
}

func (a *App) showForgot(w http.ResponseWriter, r *http.Request) {
	a.Render.Render(w, http.StatusOK, "forgot.html", Page{Title: "Forgot your password"})
}

// forgot answers the same way whether or not the email has an account.
func (a *App) forgot(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	token, to, err := a.Auth.CreateResetToken(r.Context(), r.PostFormValue("email"))
	if err != nil {
		log.Printf("forgot password: %v", err) // the user still sees the same answer
	}
	if token != "" {
		link := a.Mailer.BaseURL() + "/reset?token=" + url.QueryEscape(token)
		a.sendMailAsync(to, "Reset your PaySplit password",
			"Someone asked to reset the password for your PaySplit account.\n\n"+
				"Choose a new password here (the link works once and expires in 30 minutes):\n"+link+"\n\n"+
				"If you did not ask for this, you can ignore this email. Your password has not changed.")
	}
	a.Render.Render(w, http.StatusOK, "forgot.html", Page{Title: "Forgot your password", Data: true})
}

func (a *App) showReset(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	a.renderReset(w, r, http.StatusOK, token, "")
}

func (a *App) reset(w http.ResponseWriter, r *http.Request) {
	if !a.parseForm(w, r) {
		return
	}
	token, password := r.PostFormValue("token"), r.PostFormValue("password")
	if password != r.PostFormValue("confirm") {
		a.renderReset(w, r, http.StatusUnprocessableEntity, token, "The two passwords do not match.")
		return
	}

	email, err := a.Auth.ResetPassword(r.Context(), token, password)

	var ve auth.ValidationError
	switch {
	case errors.As(err, &ve):
		a.renderReset(w, r, http.StatusUnprocessableEntity, token, ve.Msg)
	case errors.Is(err, auth.ErrInvalidResetToken):
		a.renderReset(w, r, http.StatusGone, "", "")
	case err != nil:
		log.Printf("reset password: %v", err)
		a.renderReset(w, r, http.StatusInternalServerError, token, "Something went wrong. Please try again.")
	default:
		a.sendMailAsync(email, "Your PaySplit password was changed",
			"The password for your PaySplit account was just changed, and you were logged out everywhere.\n\n"+
				"If this was not you, reset it again now: "+a.Mailer.BaseURL()+"/forgot")
		http.Redirect(w, r, "/login?msg=reset", http.StatusSeeOther)
	}
}

func (a *App) renderReset(w http.ResponseWriter, r *http.Request, status int, token, message string) {
	// The link carries a secret: keep it out of Referer headers and caches.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	valid := token != "" && a.Auth.ResetTokenValid(r.Context(), token)
	a.Render.Render(w, status, "reset.html", Page{
		Title: "Choose a new password", Error: message, Data: resetView{Token: token, Valid: valid},
	})
}

// sendMailAsync sends in the background, so the page returns just as fast whether or not
// an account exists. Only the subject is logged, never the address.
func (a *App) sendMailAsync(to, subject, body string) {
	if a.Mailer == nil {
		log.Printf("email: not configured, %q was not sent", subject)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.Mailer.SendNow(ctx, to, subject, body); err != nil {
			log.Printf("email: could not send %q: %v", subject, err)
		}
	}()
}
