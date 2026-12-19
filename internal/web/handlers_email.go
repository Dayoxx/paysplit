package web

import (
	"context"
	"log"
	"time"
)

// flushEmails sends any emails still waiting. It runs right after an action, because
// on a serverless host nothing is allowed to keep running once the response is sent.
// It never fails the request.
func (a *App) flushEmails(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := a.Mailer.SendPending(ctx); err != nil {
		log.Printf("emails: %v", err)
	}
}
