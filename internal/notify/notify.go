// Package notify emails the in-app notifications.
// Notifications are written to the database first. Email is a best-effort second step,
// so a mail problem can never break a split.
package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
)

// Sender delivers one email. SMTPSender is the real one, tests use a fake.
type Sender interface {
	Send(ctx context.Context, to, subject, body string) error
}

type Mailer struct {
	DB        *sql.DB
	Sender    Sender
	AppURL    string // for the dashboard link in the email
	Simulated bool   // adds a note that no real money moved
}

// Claim a batch atomically: concurrent callers (a page and the cron) never take the
// same notification, and each one is tried at most 3 times, a minute apart.
const claimSQL = `
UPDATE notifications
SET email_attempts = email_attempts + 1, email_last_attempt = now()
WHERE id IN (
    SELECT id FROM notifications
    WHERE emailed_at IS NULL
      AND email_attempts < 3
      AND created_at > now() - interval '2 days'
      AND (email_last_attempt IS NULL OR email_last_attempt < now() - interval '1 minute')
    ORDER BY id
    LIMIT 20
    FOR UPDATE SKIP LOCKED)
RETURNING id, user_id, title, body`

type pending struct {
	id, userID  int64
	title, body string
}

// SendPending emails the notifications that have not gone out yet and returns how many were sent.
// It is safe to call on a nil Mailer, which is what you get when SMTP is not configured.
func (m *Mailer) SendPending(ctx context.Context) (int, error) {
	if m == nil || m.Sender == nil {
		return 0, nil
	}
	rows, err := m.DB.QueryContext(ctx, claimSQL)
	if err != nil {
		return 0, err
	}
	var batch []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.userID, &p.title, &p.body); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	sent := 0
	for _, p := range batch {
		var to string
		if err := m.DB.QueryRowContext(ctx, `SELECT email FROM users WHERE id = $1`, p.userID).Scan(&to); err != nil {
			log.Printf("notify: no address for notification %d: %v", p.id, err)
			continue
		}
		if err := m.Sender.Send(ctx, to, "PaySplit: "+p.title, m.compose(p.body)); err != nil {
			// Only the notification id is logged: never the address or the text.
			log.Printf("notify: email for notification %d failed: %v", p.id, err)
			continue
		}
		if _, err := m.DB.ExecContext(ctx, `UPDATE notifications SET emailed_at = now() WHERE id = $1`, p.id); err != nil {
			log.Printf("notify: could not mark notification %d as sent: %v", p.id, err)
		}
		sent++
	}
	return sent, nil
}

func (m *Mailer) compose(body string) string {
	var b strings.Builder
	b.WriteString(body)
	b.WriteString("\n\n")
	if m.AppURL != "" {
		fmt.Fprintf(&b, "Open your dashboard: %s/dashboard\n\n", strings.TrimRight(m.AppURL, "/"))
	}
	if m.Simulated {
		b.WriteString("Payments in this app are simulated. No real money moved.\n\n")
	}
	b.WriteString("PaySplit")
	return b.String()
}

// SendNow emails one message straight away. It is for messages that must not sit in the
// notifications table, such as password reset links.
func (m *Mailer) SendNow(ctx context.Context, to, subject, body string) error {
	if m == nil || m.Sender == nil {
		return errors.New("email is not configured")
	}
	return m.Sender.Send(ctx, to, subject, body)
}

// BaseURL is the public address of the app, for links in emails.
func (m *Mailer) BaseURL() string {
	if m == nil {
		return ""
	}
	return strings.TrimRight(m.AppURL, "/")
}
