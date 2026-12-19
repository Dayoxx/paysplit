package beneficiary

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

func setup(t *testing.T) (*Service, int64, int64) {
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

	var a, b int64
	for i, dst := range []*int64{&a, &b} {
		email := []string{"a@t.com", "b@t.com"}[i]
		if err := db.QueryRow(
			`INSERT INTO users (email, password_hash, full_name) VALUES ($1,'x','Test') RETURNING id`, email,
		).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	return &Service{DB: db}, a, b
}

func mustAdd(t *testing.T, s *Service, user int64, name, bank, acct string) int64 {
	t.Helper()
	id, err := s.Add(ctx, user, name, bank, acct)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAddAndListMasksTheAccountNumber(t *testing.T) {
	s, a, _ := setup(t)
	mustAdd(t, s, a, "Mama Okafor", "058", "0123456789")
	list, err := s.List(ctx, a)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err = %v; want one beneficiary", list, err)
	}
	if list[0].Masked != "******6789" || list[0].Name != "Mama Okafor" {
		t.Fatalf("got %+v", list[0])
	}
}

func TestValidation(t *testing.T) {
	s, a, _ := setup(t)
	bad := []struct{ name, bank, acct string }{
		{"Mama", "058", "012345678"},      // 9 digits
		{"Mama", "058", "01234567890"},    // 11 digits
		{"Mama", "05", "0123456789"},      // bank code too short
		{"Mama", "abc", "0123456789"},     // bank code not numeric
		{"", "058", "0123456789"},         // no name
		{"<script>", "058", "0123456789"}, // not a name
	}
	for _, c := range bad {
		_, err := s.Add(ctx, a, c.name, c.bank, c.acct)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%+v: err = %v, want ValidationError", c, err)
		}
	}
	if list, _ := s.List(ctx, a); len(list) != 0 {
		t.Fatalf("list = %+v, want nothing saved", list)
	}
}

func TestDuplicateRejectedButRemovedCanBeAddedAgain(t *testing.T) {
	s, a, _ := setup(t)
	id := mustAdd(t, s, a, "Mama", "058", "0123456789")
	if _, err := s.Add(ctx, a, "Mama", "058", "0123456789"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
	if err := s.Archive(ctx, a, id); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx, a); len(list) != 0 {
		t.Fatalf("list = %+v, want it empty after removal", list)
	}
	mustAdd(t, s, a, "Mama Okafor", "058", "0123456789")
	if list, _ := s.List(ctx, a); len(list) != 1 || list[0].Name != "Mama Okafor" {
		t.Fatalf("list = %+v, want the beneficiary back under the new name", list)
	}
}

func TestOtherUsersCannotSeeOrRemoveMine(t *testing.T) {
	s, a, b := setup(t)
	id := mustAdd(t, s, a, "Mama", "058", "0123456789")

	if err := s.Archive(ctx, b, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if list, _ := s.List(ctx, a); len(list) != 1 {
		t.Fatalf("user A's list = %+v, want it untouched", list)
	}
	if list, _ := s.List(ctx, b); len(list) != 0 {
		t.Fatalf("user B sees %+v, want nothing", list)
	}
	// The same account can belong to both users independently.
	mustAdd(t, s, b, "Mama", "058", "0123456789")
}

func TestCannotRemoveWhileARuleUsesThem(t *testing.T) {
	s, a, _ := setup(t)
	id := mustAdd(t, s, a, "Mama", "058", "0123456789")
	if _, err := s.DB.Exec(
		`INSERT INTO rules (user_id, destination, beneficiary_id, fixed_amount) VALUES ($1, 'beneficiary', $2, 1000000)`,
		a, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive(ctx, a, id); !errors.Is(err, ErrInUse) {
		t.Fatalf("err = %v, want ErrInUse", err)
	}
	if list, _ := s.List(ctx, a); len(list) != 1 {
		t.Fatalf("list = %+v, want the beneficiary still active", list)
	}
}
