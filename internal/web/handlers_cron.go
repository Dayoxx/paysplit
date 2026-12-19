package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// cronSplit is called by the host's scheduler (Vercel Cron). It is protected by
// a secret: if CRON_SECRET is not set, the endpoint does not exist.
func (a *App) cronSplit(w http.ResponseWriter, r *http.Request) {
	if a.CronSecret == "" {
		http.NotFound(w, r)
		return
	}
	want := []byte("Bearer " + a.CronSecret)
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()
	sum, err := a.Scheduler.RunDue(ctx)
	if err != nil {
		log.Printf("cron split: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	a.flushEmails(r.Context())
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sum)
}
