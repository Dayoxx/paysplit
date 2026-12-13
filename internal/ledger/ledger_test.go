package ledger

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

// testDB connects to the TEST database and wipes it. It refuses to run
// against any database whose name does not contain "_test", so your real
// data is safe.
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
	if _, err := db.Exec(`TRUNCATE ledger_entries, accounts, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	return db
}

// newAccounts creates one user with a collection account and a savings account.
func newAccounts(t *testing.T, db *sql.DB) (collectionID, savingsID int64) {
	t.Helper()
	var userID int64
	if err := db.QueryRow(
		`INSERT INTO users (email, password_hash, full_name) VALUES ('t@t.com', 'x', 'Test') RETURNING id`,
	).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(
		`INSERT INTO accounts (user_id, type) VALUES ($1, 'collection') RETURNING id`, userID,
	).Scan(&collectionID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(
		`INSERT INTO accounts (user_id, type) VALUES ($1, 'savings') RETURNING id`, userID,
	).Scan(&savingsID); err != nil {
		t.Fatal(err)
	}
	return collectionID, savingsID
}

func balance(t *testing.T, db *sql.DB, accountID int64) int64 {
	t.Helper()
	b, err := Balance(ctx, db, accountID)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// move runs Move inside its own transaction, committing on success and rolling back on error.
func move(db *sql.DB, from, to, amount int64, reference string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := Move(ctx, tx, from, to, amount, "transfer", reference); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func TestBalanceIsSumOfEntries(t *testing.T) {
	db := testDB(t)
	collection, _ := newAccounts(t, db)

	if err := Add(ctx, db, collection, 60_000_000, "pay_in", "r1"); err != nil {
		t.Fatal(err)
	}
	if err := Add(ctx, db, collection, -1_000_000, "fee", "r2"); err != nil {
		t.Fatal(err)
	}
	if got := balance(t, db, collection); got != 59_000_000 {
		t.Fatalf("balance = %d, want 59000000", got)
	}
}

func TestDuplicateReferenceIsRejected(t *testing.T) {
	db := testDB(t)
	collection, _ := newAccounts(t, db)

	if err := Add(ctx, db, collection, 500_000, "pay_in", "same-ref"); err != nil {
		t.Fatal(err)
	}
	err := Add(ctx, db, collection, 500_000, "pay_in", "same-ref")
	if !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
	if got := balance(t, db, collection); got != 500_000 {
		t.Fatalf("balance = %d, want 500000 (the duplicate must not count)", got)
	}
}

func TestMoveKeepsTotalUnchanged(t *testing.T) {
	db := testDB(t)
	collection, savings := newAccounts(t, db)
	if err := Add(ctx, db, collection, 100_000, "pay_in", "in-1"); err != nil {
		t.Fatal(err)
	}

	if err := move(db, collection, savings, 40_000, "m1"); err != nil {
		t.Fatal(err)
	}

	c, s := balance(t, db, collection), balance(t, db, savings)
	if c != 60_000 || s != 40_000 {
		t.Fatalf("collection = %d, savings = %d, want 60000 and 40000", c, s)
	}
	if c+s != 100_000 {
		t.Fatalf("total = %d, want 100000: money was created or lost", c+s)
	}
}

func TestMoveRejectsInsufficientFunds(t *testing.T) {
	db := testDB(t)
	collection, savings := newAccounts(t, db)
	if err := Add(ctx, db, collection, 10_000, "pay_in", "in-1"); err != nil {
		t.Fatal(err)
	}

	err := move(db, collection, savings, 20_000, "m1")
	if !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	if c, s := balance(t, db, collection), balance(t, db, savings); c != 10_000 || s != 0 {
		t.Fatalf("collection = %d, savings = %d, want 10000 and 0", c, s)
	}
}

func TestMoveRetryDoesNotMoveMoneyTwice(t *testing.T) {
	db := testDB(t)
	collection, savings := newAccounts(t, db)
	if err := Add(ctx, db, collection, 100_000, "pay_in", "in-1"); err != nil {
		t.Fatal(err)
	}

	if err := move(db, collection, savings, 40_000, "m1"); err != nil {
		t.Fatal(err)
	}
	err := move(db, collection, savings, 40_000, "m1") // the retry
	if !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
	if c, s := balance(t, db, collection), balance(t, db, savings); c != 60_000 || s != 40_000 {
		t.Fatalf("collection = %d, savings = %d, want 60000 and 40000", c, s)
	}
}
