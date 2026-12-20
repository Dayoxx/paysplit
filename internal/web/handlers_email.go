package web

import (
	"context"
	"log"
	"time"
)

// flushEmails sends any emails still waiting. It runs right after an action, because
// on a serverless or sleeping host nothing is allowed to keep running once the
// response is sent. It never fails the request.
func (a *App) flushEmails(ctx context.Context) {
	if a.Mailer == nil {
		log.Print("emails: skipped, the mailer is not connected to the app")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	n, err := a.Mailer.SendPending(ctx)
	if err != nil {
		log.Printf("emails: %v", err)
		return
	}
	if n > 0 {
		log.Printf("emails: sent %d", n)
	}
}
