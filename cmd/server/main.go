package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/dayoxx/paysplit"
	"github.com/dayoxx/paysplit/internal/config"
	"github.com/dayoxx/paysplit/internal/db"
	"github.com/dayoxx/paysplit/internal/kyc"
	"github.com/dayoxx/paysplit/internal/notify"
	"github.com/dayoxx/paysplit/internal/provider"
	"github.com/dayoxx/paysplit/internal/web"
)

func main() {
	_ = godotenv.Load()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer conn.Close()

	// The templates and static files are embedded in the program itself.
	templates, err := fs.Sub(paysplit.Files, "web/templates")
	if err != nil {
		log.Fatalf("templates: %v", err)
	}
	static, err := fs.Sub(paysplit.Files, "web/static")
	if err != nil {
		log.Fatalf("static files: %v", err)
	}

	var verifier kyc.Verifier // stays nil, and the page says "not available", if no key is set
	if cfg.BytidAPIKey != "" {
		verifier = kyc.NewBytid(cfg.BytidBaseURL, cfg.BytidAPIKey)
	}

	var prov provider.Provider
	switch cfg.ProviderMode {
	case "simulated":
		prov = &provider.Simulator{DB: conn}
	case "hepaid":
		if cfg.HePaidBaseURL == "" || cfg.HePaidSecretKey == "" {
			log.Fatal("PROVIDER_MODE=hepaid needs HEPAID_BASE_URL and HEPAID_SECRET_KEY")
		}
		prov = provider.NewHePaid(cfg.HePaidBaseURL, cfg.HePaidSecretKey)
	default:
		log.Fatalf("PROVIDER_MODE must be simulated or hepaid, got %q", cfg.ProviderMode)
	}

	var mailer *notify.Mailer // stays nil, and no email is sent, if email is not set up
	sender, err := notify.NewSender(notify.Settings{
		Transport: cfg.EmailTransport, Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser,
		Password: cfg.SMTPPassword, From: cfg.SMTPFrom, APIURL: cfg.ZeptoAPIURL,
	})
	if err != nil {
		log.Printf("email is off: %v", err)
	} else {
		log.Printf("email is on, transport: %s", cfg.EmailTransport)
		mailer = &notify.Mailer{
			DB:        conn,
			Sender:    sender,
			AppURL:    cfg.AppBaseURL,
			Simulated: cfg.ProviderMode == "simulated",
		}
	}

	handler, err := web.NewRouter(conn, web.Options{
		SessionSecret: cfg.SessionSecret,
		SecureCookies: strings.HasPrefix(cfg.AppBaseURL, "https://"),
		TemplateFS:    templates,
		StaticFS:      static,
		Verifier:      verifier,
		Provider:      prov,
		Simulated:     cfg.ProviderMode == "simulated",
		CronSecret:    cfg.CronSecret,
		Mailer:        mailer,
	})
	if err != nil {
		log.Fatalf("web: %v", err)
	}

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 60 * time.Second,
	}

	// Start the server in the background so we can listen for a shutdown signal.
	go func() {
		log.Printf("listening on : %s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()

	// Wait for Ctrl+C or a stop signal from the host, then shut down cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
