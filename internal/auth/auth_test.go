package auth

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

var ctx = context.Background()

func testService(t *testing.T) *Service {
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
	return &Service{DB: db, Secret: []byte("test-secret")}
}

func count(t *testing.T, s *Service, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSignupCreatesUserKYCAndAccounts(t *testing.T) {
	s := testService(t)
	u, err := s.Signup(ctx, "Ada@Example.com", "correct-horse", "Ada Obi")
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "ada@example.com" {
		t.Errorf("email = %q, want it lowercased", u.Email)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM kyc WHERE user_id = $1 AND status = 'not_started'`, u.ID); n != 1 {
		t.Errorf("kyc rows = %d, want 1", n)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM accounts WHERE user_id = $1`, u.ID); n != 2 {
		t.Errorf("accounts = %d, want 2 (collection and savings)", n)
	}
}

func TestPasswordIsStoredHashed(t *testing.T) {
	s := testService(t)
	if _, err := s.Signup(ctx, "a@b.com", "correct-horse", "Ada"); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.DB.QueryRow(`SELECT password_hash FROM users`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == "correct-horse" || !strings.HasPrefix(stored, "$2") {
		t.Fatalf("password_hash = %q, want a bcrypt hash", stored)
	}
}

func TestDuplicateEmailRejected(t *testing.T) {
	s := testService(t)
	if _, err := s.Signup(ctx, "a@b.com", "correct-horse", "Ada"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Signup(ctx, "A@B.COM", "another-pass", "Someone Else")
	if !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("err = %v, want ErrEmailTaken", err)
	}
}

func TestSignupValidation(t *testing.T) {
	s := testService(t)
	cases := []struct{ email, password, name string }{
		{"not-an-email", "correct-horse", "Ada"},
		{"a@b.com", "short", "Ada"},
		{"a@b.com", strings.Repeat("x", 73), "Ada"},
		{"a@b.com", "correct-horse", "  "},
	}
	for _, c := range cases {
		_, err := s.Signup(ctx, c.email, c.password, c.name)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("signup(%q, %d chars, %q): err = %v, want ValidationError", c.email, len(c.password), c.name, err)
		}
	}
	if n := count(t, s, `SELECT COUNT(*) FROM users`); n != 0 {
		t.Errorf("users = %d, want 0: invalid signups must leave nothing behind", n)
	}
}

func TestLoginFailuresLookTheSame(t *testing.T) {
	s := testService(t)
	if _, err := s.Signup(ctx, "a@b.com", "correct-horse", "Ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "a@b.com", "correct-horse"); err != nil {
		t.Fatalf("valid login failed: %v", err)
	}
	_, wrongPassword := s.Login(ctx, "a@b.com", "wrong-password")
	_, unknownEmail := s.Login(ctx, "nobody@b.com", "wrong-password")
	if !errors.Is(wrongPassword, ErrInvalidCredentials) || !errors.Is(unknownEmail, ErrInvalidCredentials) {
		t.Fatalf("errors = %v and %v, want both ErrInvalidCredentials", wrongPassword, unknownEmail)
	}
}

func TestSessionLifecycle(t *testing.T) {
	s := testService(t)
	u, err := s.Signup(ctx, "a@b.com", "correct-horse", "Ada")
	if err != nil {
		t.Fatal(err)
	}

	token, _, err := s.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UserFromToken(ctx, token)
	if err != nil || got.ID != u.ID {
		t.Fatalf("UserFromToken = %+v, %v; want user %d", got, err, u.ID)
	}

	// The database must not hold the token itself.
	if n := count(t, s, `SELECT COUNT(*) FROM sessions WHERE token_hash = $1`, token); n != 0 {
		t.Fatal("the raw token is stored in the database")
	}

	// Expired sessions stop working.
	if _, err := s.DB.Exec(`UPDATE sessions SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserFromToken(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expired session: err = %v, want ErrNoSession", err)
	}

	// Logging out kills a session at once.
	token2, _, _ := s.CreateSession(ctx, u.ID)
	if err := s.DeleteSession(ctx, token2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserFromToken(ctx, token2); !errors.Is(err, ErrNoSession) {
		t.Fatalf("after logout: err = %v, want ErrNoSession", err)
	}
}

func TestPasswordResetFlow(t *testing.T) {
	s := testService(t)
	u, err := s.Signup(ctx, "a@b.com", "old-password", "Ada")
	if err != nil {
		t.Fatal(err)
	}
	session, _, _ := s.CreateSession(ctx, u.ID)

	token, to, err := s.CreateResetToken(ctx, " A@B.com ")
	if err != nil || token == "" || to != "a@b.com" {
		t.Fatalf("token = %q, to = %q, err = %v", token, to, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM password_resets WHERE token_hash = $1`, token); n != 0 {
		t.Fatal("the raw token is stored in the database")
	}
	if !s.ResetTokenValid(ctx, token) {
		t.Fatal("a fresh token should be valid")
	}

	if _, err := s.ResetPassword(ctx, token, "brand-new-pass"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "a@b.com", "brand-new-pass"); err != nil {
		t.Fatalf("the new password does not work: %v", err)
	}
	if _, err := s.Login(ctx, "a@b.com", "old-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password: err = %v, want ErrInvalidCredentials", err)
	}
	if _, err := s.UserFromToken(ctx, session); !errors.Is(err, ErrNoSession) {
		t.Fatalf("old session: err = %v, want ErrNoSession (logged out everywhere)", err)
	}
	if _, err := s.ResetPassword(ctx, token, "another-pass-1"); !errors.Is(err, ErrInvalidResetToken) {
		t.Fatalf("second use: err = %v, want ErrInvalidResetToken", err)
	}
}

func TestResetForUnknownEmailLooksTheSame(t *testing.T) {
	s := testService(t)
	token, to, err := s.CreateResetToken(ctx, "nobody@b.com")
	if token != "" || to != "" || err != nil {
		t.Fatalf("token = %q, to = %q, err = %v; want all empty", token, to, err)
	}
}

func TestResetLinksAreRateLimited(t *testing.T) {
	s := testService(t)
	if _, err := s.Signup(ctx, "a@b.com", "old-password", "Ada"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if token, _, err := s.CreateResetToken(ctx, "a@b.com"); err != nil || token == "" {
			t.Fatalf("request %d: token = %q, err = %v", i+1, token, err)
		}
	}
	if token, _, err := s.CreateResetToken(ctx, "a@b.com"); err != nil || token != "" {
		t.Fatalf("fourth request: token = %q, err = %v; want it refused quietly", token, err)
	}
}

func TestResetLinkExpires(t *testing.T) {
	s := testService(t)
	if _, err := s.Signup(ctx, "a@b.com", "old-password", "Ada"); err != nil {
		t.Fatal(err)
	}
	token, _, _ := s.CreateResetToken(ctx, "a@b.com")
	if _, err := s.DB.Exec(`UPDATE password_resets SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if s.ResetTokenValid(ctx, token) {
		t.Fatal("an expired token must not be valid")
	}
	if _, err := s.ResetPassword(ctx, token, "brand-new-pass"); !errors.Is(err, ErrInvalidResetToken) {
		t.Fatalf("err = %v, want ErrInvalidResetToken", err)
	}
}

func TestWeakNewPasswordDoesNotWasteTheLink(t *testing.T) {
	s := testService(t)
	if _, err := s.Signup(ctx, "a@b.com", "old-password", "Ada"); err != nil {
		t.Fatal(err)
	}
	token, _, _ := s.CreateResetToken(ctx, "a@b.com")
	_, err := s.ResetPassword(ctx, token, "short")
	var ve ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want ValidationError", err)
	}
	if !s.ResetTokenValid(ctx, token) {
		t.Fatal("the link should still work after a rejected password")
	}
}
