package web

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/dayoxx/paysplit/internal/auth"
)

// App holds what every handler needs.
type App struct {
	DB            *sql.DB
	Auth          *auth.Service
	Render        *Renderer
	SecureCookies bool
}

type Options struct {
	SessionSecret string
	SecureCookies bool
	TemplateDir   string
	StaticDir     string
}

func NewRouter(conn *sql.DB, opt Options) (http.Handler, error) {
	renderer, err := NewRenderer(opt.TemplateDir)
	if err != nil {
		return nil, err
	}
	a := &App{
		DB: conn,
		Auth: &auth.Service{
			DB:         conn,
			Secret:     []byte(opt.SessionSecret),
			SessionTTL: 7 * 24 * time.Hour,
		},
		Render:        renderer,
		SecureCookies: opt.SecureCookies,
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := conn.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir(opt.StaticDir))))

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
	})

	// Public pages
	mux.HandleFunc("GET /signup", a.showSignup)
	mux.HandleFunc("POST /signup", a.signup)
	mux.HandleFunc("GET /login", a.showLogin)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)

	// Pages that need a logged-in user
	mux.Handle("GET /dashboard", a.RequireLogin(a.dashboard))

	return a.CSRF(mux), nil
}
