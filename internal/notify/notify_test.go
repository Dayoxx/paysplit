package notify

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

var ctx = context.Background()

type sentMail struct{ to, subject, body string }

type fakeSender struct {
	mu    sync.Mutex
	calls []sentMail
	fail  bool
}

func (f *fakeSender) Send(_ context.Context, to, subject, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, sentMail{to, subject, body})
	if f.fail {
		return errors.New("simulated outage")
	}
	return nil
}

func (f *fakeSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	_ = godotenv.Load("../../.env")
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	if !strings.Contains(url, "_test") {
		t.Fatal("TEST_DATABASE_URL must point at a database with _test in its name")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`TRUNCATE users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	return db
}

func addNotification(t *testing.T, db *sql.DB, email, title, body string) {
	t.Helper()
	var uid int64
	if err := db.QueryRow(
		`INSERT INTO users (email, password_hash, full_name) VALUES ($1,'x','Test') RETURNING id`, email).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO notifications (user_id, kind, title, body) VALUES ($1,'split_completed',$2,$3)`, uid, title, body); err != nil {
		t.Fatal(err)
	}
}

func TestEachNotificationIsEmailedOnceToItsOwner(t *testing.T) {
	db := testDB(t)
	addNotification(t, db, "ada@t.com", "Split completed", "3 transfer(s) succeeded and 0 failed.")
	fs := &fakeSender{}
	m := &Mailer{DB: db, Sender: fs, AppURL: "https://paysplit.test", Simulated: true}

	n, err := m.SendPending(ctx)
	if err != nil || n != 1 {
		t.Fatalf("sent = %d, err = %v; want 1", n, err)
	}
	got := fs.calls[0]
	if got.to != "ada@t.com" || got.subject != "PaySplit: Split completed" {
		t.Fatalf("mail = %+v", got)
	}
	if !strings.Contains(got.body, "https://paysplit.test/dashboard") || !strings.Contains(got.body, "simulated") {
		t.Fatalf("body = %q, want a dashboard link and the simulated note", got.body)
	}
	if n, _ := m.SendPending(ctx); n != 0 || fs.count() != 1 {
		t.Fatalf("second call sent %d, total %d; want nothing more", n, fs.count())
	}
}

func TestFailedEmailIsRetriedThenGivenUp(t *testing.T) {
	db := testDB(t)
	addNotification(t, db, "ada@t.com", "Transfer failed", "A transfer failed.")
	fs := &fakeSender{fail: true}
	m := &Mailer{DB: db, Sender: fs}

	m.SendPending(ctx)
	m.SendPending(ctx) // straight away: too soon, so no second attempt
	if fs.count() != 1 {
		t.Fatalf("attempts = %d, want 1 (retries wait a minute)", fs.count())
	}
	for i := 0; i < 4; i++ {
		if _, err := db.Exec(`UPDATE notifications SET email_last_attempt = now() - interval '2 minutes'`); err != nil {
			t.Fatal(err)
		}
		m.SendPending(ctx)
	}
	if fs.count() != 3 {
		t.Fatalf("attempts = %d, want exactly 3 before giving up", fs.count())
	}
}

func TestOldNotificationsAreNotEmailed(t *testing.T) {
	db := testDB(t)
	addNotification(t, db, "ada@t.com", "Old news", "From long ago.")
	if _, err := db.Exec(`UPDATE notifications SET created_at = now() - interval '3 days'`); err != nil {
		t.Fatal(err)
	}
	fs := &fakeSender{}
	if n, _ := (&Mailer{DB: db, Sender: fs}).SendPending(ctx); n != 0 || fs.count() != 0 {
		t.Fatalf("sent = %d, want 0", n)
	}
}

func TestNilMailerDoesNothing(t *testing.T) {
	var m *Mailer // SMTP is not configured
	if n, err := m.SendPending(ctx); n != 0 || err != nil {
		t.Fatalf("n = %d, err = %v; want 0 and nil", n, err)
	}
}

func TestUserTextCannotAddEmailHeaders(t *testing.T) {
	msg := string(buildMessage("PaySplit <noreply@t.com>", "ada@t.com",
		"Hello\r\nBcc: evil@x.com", "Pay ₦5,000 to Ada.", time.Now()))
	headers, _, _ := strings.Cut(msg, "\r\n\r\n")
	for _, line := range strings.Split(headers, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Fatalf("an injected header got through: %q", line)
		}
	}
	if !strings.Contains(headers, "Content-Transfer-Encoding: quoted-printable") {
		t.Fatal("the body must be encoded so the ₦ sign survives")
	}
}
