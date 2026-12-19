package kyc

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

type fakeVerifier struct {
	matched bool
	err     error
	calls   int
}

func (f *fakeVerifier) VerifyBVN(_ context.Context, _ BVNRequest) (Result, error) {
	f.calls++
	return Result{Matched: f.matched, Reference: "ref-123"}, f.err
}

func setup(t *testing.T, v *fakeVerifier) (*Service, int64) {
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

	var userID int64
	if err := db.QueryRow(
		`INSERT INTO users (email, password_hash, full_name) VALUES ('t@t.com','x','Adaeze Okafor') RETURNING id`,
	).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO kyc (user_id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	s := &Service{DB: db}
	if v != nil { // avoids a non-nil interface holding a nil pointer
		s.Verifier = v
	}
	return s, userID
}

func submit(s *Service, id int64, number string) error {
	return s.SubmitID(ctx, id, number, "Adaeze", "Okafor", "1990-01-15")
}

func record(t *testing.T, s *Service, userID int64) Record {
	t.Helper()
	r, err := s.Get(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMatchedIDMovesToPending(t *testing.T) {
	s, id := setup(t, &fakeVerifier{matched: true})
	if err := submit(s, id, "22212345642"); err != nil {
		t.Fatal(err)
	}
	if r := record(t, s, id); r.Status != StatusPending || r.IDType != "BVN" {
		t.Fatalf("record = %+v, want pending BVN", r)
	}
}

func TestNoMatchFails(t *testing.T) {
	s, id := setup(t, &fakeVerifier{matched: false})
	if err := submit(s, id, "22212345600"); err != nil {
		t.Fatal(err)
	}
	if r := record(t, s, id); r.Status != StatusFailed {
		t.Fatalf("status = %s, want failed", r.Status)
	}
}

func TestBadInputNeverReachesTheVerifier(t *testing.T) {
	v := &fakeVerifier{matched: true}
	s, id := setup(t, v)
	bad := []struct{ number, first, last, dob string }{
		{"123", "Adaeze", "Okafor", "1990-01-15"},           // BVN too short
		{"1234567890a", "Adaeze", "Okafor", "1990-01-15"},   // not all digits
		{"22212345642", "", "Okafor", "1990-01-15"},         // no first name
		{"22212345642", "Adaeze", "<script>", "1990-01-15"}, // not a name
		{"22212345642", "Adaeze", "Okafor", "not-a-date"},   // bad date
		{"22212345642", "Adaeze", "Okafor", "2999-01-01"},   // in the future
	}
	for _, c := range bad {
		err := s.SubmitID(ctx, id, c.number, c.first, c.last, c.dob)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%+v: err = %v, want ValidationError", c, err)
		}
	}
	if v.calls != 0 {
		t.Fatalf("verifier called %d times, want 0", v.calls)
	}
}

func TestIDNumberIsNeverStored(t *testing.T) {
	s, id := setup(t, &fakeVerifier{matched: true})
	const number = "12345678901"
	if err := submit(s, id, number); err != nil {
		t.Fatal(err)
	}
	var dump string
	if err := s.DB.QueryRow(`SELECT COALESCE(string_agg(row_to_json(k)::text, ' '), '') FROM kyc k`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, number) {
		t.Fatalf("the BVN appears in the kyc table: %s", dump)
	}
}

func TestProviderOutageLeavesStatusUnchanged(t *testing.T) {
	s, id := setup(t, &fakeVerifier{err: errors.New("timeout")})
	if err := submit(s, id, "22212345642"); err == nil {
		t.Fatal("want an error when the verifier gives no clear answer")
	}
	if r := record(t, s, id); r.Status != StatusNotStarted {
		t.Fatalf("status = %s, want not_started", r.Status)
	}
}

func TestVerifiedUserIsNotReverified(t *testing.T) {
	v := &fakeVerifier{matched: false}
	s, id := setup(t, v)
	if _, err := s.DB.Exec(`UPDATE kyc SET status = 'verified', verified_at = now() WHERE user_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := submit(s, id, "22212345642"); !errors.Is(err, ErrAlreadyVerified) {
		t.Fatalf("err = %v, want ErrAlreadyVerified", err)
	}
	if r := record(t, s, id); r.Status != StatusVerified || v.calls != 0 {
		t.Fatalf("status = %s, verifier calls = %d; want verified and 0", r.Status, v.calls)
	}
}

func TestNotConfigured(t *testing.T) {
	s, id := setup(t, nil)
	if err := submit(s, id, "22212345642"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
}
