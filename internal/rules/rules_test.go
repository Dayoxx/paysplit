package rules

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

var ctx = context.Background()

type env struct {
	s            *Service
	userA, userB int64
	benA, benB   int64
}

func setup(t *testing.T) env {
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

	e := env{s: &Service{DB: db}}
	for i, dst := range []*int64{&e.userA, &e.userB} {
		if err := db.QueryRow(`INSERT INTO users (email, password_hash, full_name) VALUES ($1,'x','Test') RETURNING id`,
			[]string{"a@t.com", "b@t.com"}[i]).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	for i, pair := range [][2]any{{e.userA, &e.benA}, {e.userB, &e.benB}} {
		if err := db.QueryRow(
			`INSERT INTO beneficiaries (user_id, name, bank_code, account_number) VALUES ($1,'Mama','058',$2) RETURNING id`,
			pair[0], []string{"0123456789", "0987654321"}[i]).Scan(pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestRuleNeedsAnAmountAndSaneValues(t *testing.T) {
	e := setup(t)
	cases := []struct{ fixed, bps int64 }{{0, 0}, {-1, 0}, {0, -5}, {0, 10001}}
	for _, c := range cases {
		err := e.s.Add(ctx, e.userA, true, 0, c.fixed, c.bps)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%+v: err = %v, want ValidationError", c, err)
		}
	}
	if list, _ := e.s.List(ctx, e.userA); len(list) != 0 {
		t.Fatalf("list = %+v, want nothing saved", list)
	}
}

func TestSavingsAndBeneficiaryRulesAreListed(t *testing.T) {
	e := setup(t)
	if err := e.s.Add(ctx, e.userA, true, 0, 20_000_000, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Add(ctx, e.userA, false, e.benA, 10_000_000, 1000); err != nil {
		t.Fatal(err)
	}
	list, err := e.s.List(ctx, e.userA)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, err = %v; want 2 rules", list, err)
	}
	if !list[0].ToSavings || list[0].Name != "Savings wallet" || list[0].Fixed != 20_000_000 {
		t.Errorf("first rule = %+v", list[0])
	}
	if list[1].ToSavings || list[1].Name != "Mama" || list[1].BasisPoints != 1000 {
		t.Errorf("second rule = %+v", list[1])
	}
}

func TestPercentagesCannotExceed100(t *testing.T) {
	e := setup(t)
	for _, bps := range []int64{6000, 4000} { // exactly 100% is allowed
		if err := e.s.Add(ctx, e.userA, true, 0, 0, bps); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.s.Add(ctx, e.userA, true, 0, 0, 1); !errors.Is(err, ErrOverAllocated) {
		t.Fatalf("err = %v, want ErrOverAllocated", err)
	}
	// A fixed-amount rule adds no percentage, so it is still allowed.
	if err := e.s.Add(ctx, e.userA, true, 0, 1_000_000, 0); err != nil {
		t.Fatalf("fixed rule rejected: %v", err)
	}
	// Another user's percentages are counted separately.
	if err := e.s.Add(ctx, e.userB, true, 0, 0, 10000); err != nil {
		t.Fatalf("user B rejected: %v", err)
	}
}

func TestPercentCapHoldsUnderConcurrentRequests(t *testing.T) {
	e := setup(t)
	var wg sync.WaitGroup
	results := make(chan error, 5)
	for i := 0; i < 5; i++ { // five requests at once, 30% each
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- e.s.Add(ctx, e.userA, true, 0, 0, 3000)
		}()
	}
	wg.Wait()
	close(results)

	ok := 0
	for err := range results {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrOverAllocated) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 3 { // 3 x 30% = 90% fits, a 4th would make 120%
		t.Fatalf("%d rules were accepted, want exactly 3", ok)
	}
	var total int64
	if err := e.s.DB.QueryRow(`SELECT COALESCE(SUM(basis_points), 0) FROM rules WHERE user_id = $1`, e.userA).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 9000 {
		t.Fatalf("total = %d basis points, want 9000", total)
	}
}

func TestCannotUseSomeoneElsesBeneficiary(t *testing.T) {
	e := setup(t)
	err := e.s.Add(ctx, e.userA, false, e.benB, 1_000_000, 0)
	var ve ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want ValidationError", err)
	}
}

func TestOnlyTheOwnerCanDeleteARule(t *testing.T) {
	e := setup(t)
	if err := e.s.Add(ctx, e.userA, true, 0, 1_000_000, 0); err != nil {
		t.Fatal(err)
	}
	list, _ := e.s.List(ctx, e.userA)
	if err := e.s.Delete(ctx, e.userB, list[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if list, _ := e.s.List(ctx, e.userA); len(list) != 1 {
		t.Fatal("user B deleted user A's rule")
	}
	if err := e.s.Delete(ctx, e.userA, list[0].ID); err != nil {
		t.Fatal(err)
	}
}
