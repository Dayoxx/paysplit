package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/dayoxx/paysplit/internal/config"
	"github.com/dayoxx/paysplit/internal/db"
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

	handler, err := web.NewRouter(conn, web.Options{
		SessionSecret: cfg.SessionSecret,
		SecureCookies: strings.HasPrefix(cfg.AppBaseURL, "https://"),
		TemplateDir:   "web/templates",
		StaticDir:     "web/static",
	})

	if err != nil {
		log.Fatalf("web: %v", err)
	}

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	/** start the server in the background so we can listen for a shutdown signal **/
	go func() {
		log.Printf("listening on : %s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()

	/** waits for ctrl+c or a stop from the host then shutdown clean**/
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
