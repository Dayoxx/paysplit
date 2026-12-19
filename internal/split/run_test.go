package split

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"github.com/dayoxx/paysplit/internal/ledger"
	"github.com/dayoxx/paysplit/internal/provider"
)

var (
	ctx   = context.Background()
	cycle = time.Date(2026, time.December, 28, 0, 0, 0, 0, time.UTC)
)

const (
	motherAcct  = "1000000001"
	brotherAcct = "1000000002"
	friendAcct  = "1000000003"
)

type fixture struct {
	userID, collection, savings int64
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// testDB connects to the TEST database and wipes it. It refuses to run
// against any database whose URL does not contain "_test".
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
	must(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`TRUNCATE users RESTART IDENTITY CASCADE`)
	must(t, err)
	return db
}

// seed creates a verified user with ₦600,000 in the collection account and the
// brief's example rules: 10% to a friend, ₦100,000 to mother, ₦50,000 to brother,
// ₦200,000 to savings.
func seed(t *testing.T, db *sql.DB) fixture {
	t.Helper()
	var f fixture
	must(t, db.QueryRow(
		`INSERT INTO users (email, password_hash, full_name) VALUES ('t@t.com','x','Test') RETURNING id`).Scan(&f.userID))
	_, err := db.Exec(`INSERT INTO kyc (user_id, status, id_type) VALUES ($1, 'verified', 'BVN')`, f.userID)
	must(t, err)
	must(t, db.QueryRow(`INSERT INTO accounts (user_id, type) VALUES ($1, 'collection') RETURNING id`, f.userID).Scan(&f.collection))
	must(t, db.QueryRow(`INSERT INTO accounts (user_id, type) VALUES ($1, 'savings') RETURNING id`, f.userID).Scan(&f.savings))

	addBeneficiary := func(name, acct string) int64 {
		var id int64
		must(t, db.QueryRow(
			`INSERT INTO beneficiaries (user_id, name, bank_code, account_number) VALUES ($1, $2, '058', $3) RETURNING id`,
			f.userID, name, acct).Scan(&id))
		return id
	}
	addRule := func(dest string, beneficiary any, fixed, bps int64) {
		_, err := db.Exec(
			`INSERT INTO rules (user_id, destination, beneficiary_id, fixed_amount, basis_points) VALUES ($1, $2, $3, $4, $5)`,
			f.userID, dest, beneficiary, fixed, bps)
		must(t, err)
	}
	addRule("beneficiary", addBeneficiary("Friend", friendAcct), 0, 1000)
	addRule("beneficiary", addBeneficiary("Mother", motherAcct), 10_000_000, 0)
	addRule("beneficiary", addBeneficiary("Brother", brotherAcct), 5_000_000, 0)
	addRule("savings", nil, 20_000_000, 0)

	must(t, ledger.Add(ctx, db, f.collection, 60_000_000, "pay_in", "seed-pay-in"))
	return f
}

func bal(t *testing.T, db *sql.DB, accountID int64) int64 {
	t.Helper()
	b, err := ledger.Balance(ctx, db, accountID)
	must(t, err)
	return b
}

func transferFor(t *testing.T, db *sql.DB, runID int64, acct string) (status, reference string) {
	t.Helper()
	must(t, db.QueryRow(
		`SELECT t.status, t.reference FROM transfers t
		 JOIN beneficiaries b ON b.id = t.beneficiary_id
		 WHERE t.split_run_id = $1 AND b.account_number = $2`, runID, acct).Scan(&status, &reference))
	return status, reference
}

func paidOut(t *testing.T, db *sql.DB, runID int64) int64 {
	t.Helper()
	var sum int64
	must(t, db.QueryRow(
		`SELECT COALESCE(SUM(amount), 0) FROM transfers
		 WHERE split_run_id = $1 AND destination = 'beneficiary' AND status = 'success'`, runID).Scan(&sum))
	return sum
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	must(t, db.QueryRow(query, args...).Scan(&n))
	return n
}

func TestRunSplitsMoneyCorrectly(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	r := &Runner{DB: db, Provider: fake}

	res, err := r.Run(ctx, f.userID, cycle, 60_000_000, "manual")
	must(t, err)

	if res.Status != "completed" {
		t.Fatalf("status = %s, want completed", res.Status)
	}
	collection, savings, paid := bal(t, db, f.collection), bal(t, db, f.savings), paidOut(t, db, res.RunID)
	if savings != 20_000_000 || collection != 19_000_000 || paid != 21_000_000 {
		t.Fatalf("collection = %d, savings = %d, paid = %d; want 19000000, 20000000, 21000000", collection, savings, paid)
	}
	if collection+savings+paid != 60_000_000 {
		t.Fatalf("money was created or lost: %d", collection+savings+paid)
	}
	for _, acct := range []string{motherAcct, brotherAcct, friendAcct} {
		status, ref := transferFor(t, db, res.RunID, acct)
		if status != "success" || fake.Payouts(ref) != 1 {
			t.Errorf("%s: status = %s, payouts = %d; want success and 1", acct, status, fake.Payouts(ref))
		}
	}
}

func TestSameCycleRunsOnlyOnce(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	r := &Runner{DB: db, Provider: fake}

	_, err := r.Run(ctx, f.userID, cycle, 60_000_000, "auto")
	must(t, err)
	_, err = r.Run(ctx, f.userID, cycle, 60_000_000, "manual") // same cycle, different trigger
	if !errors.Is(err, ErrAlreadyRan) {
		t.Fatalf("err = %v, want ErrAlreadyRan", err)
	}
	if fake.TotalPayouts() != 3 {
		t.Fatalf("payouts = %d, want 3: someone was paid twice", fake.TotalPayouts())
	}
	if got := bal(t, db, f.collection); got != 19_000_000 {
		t.Fatalf("collection = %d, want 19000000", got)
	}
}

func TestFailedTransferIsReversed(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	fake.RejectAccounts[brotherAcct] = "account closed"
	r := &Runner{DB: db, Provider: fake}

	res, err := r.Run(ctx, f.userID, cycle, 60_000_000, "manual")
	must(t, err)

	if res.Status != "partial" {
		t.Fatalf("status = %s, want partial", res.Status)
	}
	if status, _ := transferFor(t, db, res.RunID, brotherAcct); status != "failed" {
		t.Fatalf("brother's transfer = %s, want failed", status)
	}
	collection, savings, paid := bal(t, db, f.collection), bal(t, db, f.savings), paidOut(t, db, res.RunID)
	if collection != 24_000_000 { // 19,000,000 left over + 5,000,000 returned
		t.Fatalf("collection = %d, want 24000000", collection)
	}
	if collection+savings+paid != 60_000_000 {
		t.Fatalf("money was created or lost: %d", collection+savings+paid)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND kind = 'transfer_failed'`, f.userID); n != 1 {
		t.Fatalf("failure notifications = %d, want 1", n)
	}
}

// The payment goes through, but the reply is lost. A retry must find the
// existing payment instead of sending a second one.
func TestLostResponseDoesNotPayTwice(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	fake.LoseResponses = true
	r := &Runner{DB: db, Provider: fake} // RetryAfter 0: retry immediately in tests

	res, err := r.Run(ctx, f.userID, cycle, 60_000_000, "manual")
	must(t, err)
	if res.Status != "running" {
		t.Fatalf("status = %s, want running (outcome unknown)", res.Status)
	}

	fake.LoseResponses = false
	status, err := r.Retry(ctx, res.RunID)
	must(t, err)
	if status != "completed" {
		t.Fatalf("after retry: status = %s, want completed", status)
	}
	if fake.TotalPayouts() != 3 {
		t.Fatalf("payouts = %d, want 3: someone was paid twice", fake.TotalPayouts())
	}
	if got := bal(t, db, f.collection); got != 19_000_000 {
		t.Fatalf("collection = %d, want 19000000", got)
	}
}

// The provider is down, so nothing was sent. A retry sends each payment once.
func TestProviderOutageThenRetry(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	fake.Down = true
	r := &Runner{DB: db, Provider: fake}

	res, err := r.Run(ctx, f.userID, cycle, 60_000_000, "manual")
	must(t, err)
	if res.Status != "running" || fake.TotalPayouts() != 0 {
		t.Fatalf("status = %s, payouts = %d; want running and 0", res.Status, fake.TotalPayouts())
	}

	fake.Down = false
	status, err := r.Retry(ctx, res.RunID)
	must(t, err)
	if status != "completed" || fake.TotalPayouts() != 3 {
		t.Fatalf("status = %s, payouts = %d; want completed and 3", status, fake.TotalPayouts())
	}
}

func TestUnverifiedUserCannotRun(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	_, err := db.Exec(`UPDATE kyc SET status = 'pending' WHERE user_id = $1`, f.userID)
	must(t, err)
	fake := provider.NewFake()
	r := &Runner{DB: db, Provider: fake}

	_, err = r.Run(ctx, f.userID, cycle, 60_000_000, "manual")
	if !errors.Is(err, ErrKYCRequired) {
		t.Fatalf("err = %v, want ErrKYCRequired", err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM split_runs`); n != 0 || fake.TotalPayouts() != 0 {
		t.Fatalf("runs = %d, payouts = %d; want 0 and 0", n, fake.TotalPayouts())
	}
}

func TestRunRejectedWhenBalanceTooLow(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	r := &Runner{DB: db, Provider: provider.NewFake()}

	// ₦3,000,000 would need ₦650,000 but the account holds ₦600,000.
	_, err := r.Run(ctx, f.userID, cycle, 300_000_000, "manual")
	if !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM split_runs`); n != 0 {
		t.Fatalf("runs = %d, want 0: the rejected run must leave no trace", n)
	}
	if got := bal(t, db, f.collection); got != 60_000_000 {
		t.Fatalf("collection = %d, want 60000000", got)
	}
}
