package web

import "net/http"

func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	a.Render.Render(w, http.StatusOK, "dashboard.html", Page{Title: "Dashboard", User: &u})
}
