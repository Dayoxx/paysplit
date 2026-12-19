package web

import "net/http"

// landing shows the public home page. Logged-in users go straight to the dashboard.
func (a *App) landing(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if _, err := a.Auth.UserFromToken(r.Context(), c.Value); err == nil {
			http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
			return
		}
	}
	a.Render.Render(w, http.StatusOK, "landing.html", Page{Title: "Automate your salary", Theme: "landing"})
}
