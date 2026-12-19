package provider

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

func newSim(t *testing.T) *Simulator {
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
	if _, err := db.Exec(`TRUNCATE simulated_transfers`); err != nil {
		t.Fatal(err)
	}
	return &Simulator{DB: db}
}

func simReq(ref, acct string) TransferRequest {
	return TransferRequest{Reference: ref, Amount: 100000, BankCode: "058", AccountNumber: acct, AccountName: "TEST"}
}

func TestSimulatorOutcomesFollowTheAccountNumber(t *testing.T) {
	s := newSim(t)
	cases := map[string]Status{"0123456701": StatusSuccess, "0123456799": StatusFailed, "0123456798": StatusPending}
	for acct, want := range cases {
		res, err := s.Transfer(ctx, simReq("ref-"+acct, acct))
		if err != nil || res.Status != want {
			t.Errorf("%s: res = %+v, err = %v; want %s", acct, res, err, want)
		}
	}
}

func TestSimulatorIsIdempotent(t *testing.T) {
	s := newSim(t)
	first, _ := s.Transfer(ctx, simReq("same", "0123456799"))
	// Same reference, different account: the first outcome must stand.
	second, err := s.Transfer(ctx, simReq("same", "0123456701"))
	if err != nil || second.Status != first.Status || second.Status != StatusFailed {
		t.Fatalf("second = %+v, err = %v; want the original failure", second, err)
	}
}

func TestSimulatorProcessingBecomesSuccess(t *testing.T) {
	s := newSim(t)
	s.ProcessingFor = -1 // already elapsed
	if _, err := s.Transfer(ctx, simReq("slow", "0123456798")); err != nil {
		t.Fatal(err)
	}
	res, err := s.GetTransfer(ctx, "slow")
	if err != nil || res.Status != StatusSuccess {
		t.Fatalf("res = %+v, err = %v; want success once the wait has passed", res, err)
	}
}
