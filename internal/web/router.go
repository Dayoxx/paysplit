package web

import (
	"database/sql"
	"io/fs"
	"net/http"
	"time"

	"github.com/dayoxx/paysplit/internal/auth"
	"github.com/dayoxx/paysplit/internal/beneficiary"
	"github.com/dayoxx/paysplit/internal/kyc"
	"github.com/dayoxx/paysplit/internal/notify"
	"github.com/dayoxx/paysplit/internal/provider"
	"github.com/dayoxx/paysplit/internal/rules"
	"github.com/dayoxx/paysplit/internal/split"
)

// App holds what every handler needs.
type App struct {
	DB            *sql.DB
	Auth          *auth.Service
	KYC           *kyc.Service
	Beneficiaries *beneficiary.Service
	Rules         *rules.Service
	Render        *Renderer
	Runner        *split.Runner
	Scheduler     *split.Scheduler
	Mailer        *notify.Mailer
	CronSecret    string
	Simulated     bool
	SecureCookies bool
}

type Options struct {
	SessionSecret string
	SecureCookies bool
	TemplateFS    fs.FS
	StaticFS      fs.FS
	CronSecret    string
	Provider      provider.Provider
	Simulated     bool
	Mailer        *notify.Mailer
	Verifier      kyc.Verifier // nil if BYTID_API_KEY is not set
}

func NewRouter(conn *sql.DB, opt Options) (http.Handler, error) {
	renderer, err := NewRenderer(opt.TemplateFS)
	if err != nil {
		return nil, err
	}

	retryAfter := time.Minute
	if opt.Simulated {
		retryAfter = 5 * time.Second
	}

	runner := &split.Runner{DB: conn, Provider: opt.Provider, RetryAfter: retryAfter}

	a := &App{
		DB: conn,
		Auth: &auth.Service{
			DB:         conn,
			Secret:     []byte(opt.SessionSecret),
			SessionTTL: 7 * 24 * time.Hour,
		},
		KYC:           &kyc.Service{DB: conn, Verifier: opt.Verifier},
		Beneficiaries: &beneficiary.Service{DB: conn},
		Rules:         &rules.Service{DB: conn},
		// Runner:        &split.Runner{DB: conn, Provider: opt.Provider, RetryAfter: retryAfter},
		Render:        renderer,
		SecureCookies: opt.SecureCookies,
		Simulated:     opt.Simulated,
		Runner:        runner,
		Scheduler:     &split.Scheduler{Runner: runner},
		CronSecret:    opt.CronSecret,
		Mailer:        opt.Mailer,
	}
	renderer.Simulated = opt.Simulated

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := conn.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(opt.StaticFS)))

	mux.HandleFunc("GET /{$}", a.landing)

	// Public pages
	mux.HandleFunc("GET /signup", a.showSignup)
	mux.HandleFunc("POST /signup", a.signup)
	mux.HandleFunc("GET /login", a.showLogin)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /api/cron/split", a.cronSplit)
	mux.HandleFunc("GET /forgot", a.showForgot)
	mux.HandleFunc("POST /forgot", a.forgot)
	mux.HandleFunc("GET /reset", a.showReset)
	mux.HandleFunc("POST /reset", a.reset)

	// Pages that need a logged-in user
	mux.Handle("GET /dashboard", a.RequireLogin(a.dashboard))
	mux.Handle("POST /split/run", a.RequireLogin(a.requireKYC(a.runSplit)))
	mux.Handle("POST /splits/{id}/retry", a.RequireLogin(a.retrySplit))
	mux.Handle("POST /notifications/read", a.RequireLogin(a.markNotificationsRead))
	if opt.Simulated {
		mux.Handle("POST /pay-in", a.RequireLogin(a.requireKYC(a.simulatePayIn)))
		mux.Handle("POST /kyc/sandbox-verify", a.RequireLogin(a.sandboxLiveness))
	}
	mux.Handle("GET /kyc", a.RequireLogin(a.showKYC))
	mux.Handle("POST /kyc", a.RequireLogin(a.submitKYC))
	mux.Handle("GET /beneficiaries", a.RequireLogin(a.showBeneficiaries))
	mux.Handle("POST /beneficiaries", a.RequireLogin(a.addBeneficiary))
	mux.Handle("POST /beneficiaries/{id}/archive", a.RequireLogin(a.archiveBeneficiary))
	mux.Handle("GET /rules", a.RequireLogin(a.showRules))
	mux.Handle("POST /rules", a.RequireLogin(a.addRule))
	mux.Handle("POST /rules/{id}/delete", a.RequireLogin(a.deleteRule))

	return a.CSRF(mux), nil
}
