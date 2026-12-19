package split

import (
	"testing"
	"time"

	"github.com/dayoxx/paysplit/internal/ledger"
	"github.com/dayoxx/paysplit/internal/provider"
)

// at returns a clock fixed at 09:00 Lagos time on the given date.
func at(y int, m time.Month, d int) func() time.Time {
	return func() time.Time { return time.Date(y, m, d, 9, 0, 0, 0, lagos) }
}

// seed gives the user pay day 28.

func TestSchedulerSplitsOnPayDay(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	s := &Scheduler{Runner: &Runner{DB: db, Provider: fake}, Now: at(2026, time.December, 28)}

	sum, err := s.RunDue(ctx)
	must(t, err)
	if sum.Started != 1 {
		t.Fatalf("summary = %+v, want 1 split started", sum)
	}
	if c, sv := bal(t, db, f.collection), bal(t, db, f.savings); c != 19_000_000 || sv != 20_000_000 {
		t.Fatalf("collection = %d, savings = %d; want 19000000 and 20000000", c, sv)
	}
	if fake.TotalPayouts() != 3 {
		t.Fatalf("payouts = %d, want 3", fake.TotalPayouts())
	}
}

func TestSchedulerRunsOncePerCycle(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	s := &Scheduler{Runner: &Runner{DB: db, Provider: fake}, Now: at(2026, time.December, 28)}

	for i := 0; i < 3; i++ { // the trigger fires three times
		if _, err := s.RunDue(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM split_runs WHERE user_id = $1`, f.userID); n != 1 {
		t.Fatalf("runs = %d, want 1", n)
	}
	if fake.TotalPayouts() != 3 {
		t.Fatalf("payouts = %d, want 3: someone was paid twice", fake.TotalPayouts())
	}
}

func TestSchedulerIgnoresOtherDays(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	fake := provider.NewFake()
	s := &Scheduler{Runner: &Runner{DB: db, Provider: fake}, Now: at(2026, time.December, 15)}

	sum, err := s.RunDue(ctx)
	must(t, err)
	if sum.Started != 0 || fake.TotalPayouts() != 0 {
		t.Fatalf("summary = %+v, payouts = %d; want nothing to happen", sum, fake.TotalPayouts())
	}
}

func TestSchedulerSkipsUnverifiedUsers(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	_, err := db.Exec(`UPDATE kyc SET status = 'pending' WHERE user_id = $1`, f.userID)
	must(t, err)
	fake := provider.NewFake()
	s := &Scheduler{Runner: &Runner{DB: db, Provider: fake}, Now: at(2026, time.December, 28)}

	sum, err := s.RunDue(ctx)
	must(t, err)
	if sum.Started != 0 || fake.TotalPayouts() != 0 {
		t.Fatalf("summary = %+v, payouts = %d; want nothing to happen", sum, fake.TotalPayouts())
	}
}

func TestSchedulerSkipsWhenThereIsNothingNewToSplit(t *testing.T) {
	db := testDB(t)
	seed(t, db)
	fake := provider.NewFake()
	r := &Runner{DB: db, Provider: fake}

	if _, err := (&Scheduler{Runner: r, Now: at(2026, time.December, 28)}).RunDue(ctx); err != nil {
		t.Fatal(err)
	}
	// A month later no new salary has arrived, only the leftover is there.
	sum, err := (&Scheduler{Runner: r, Now: at(2027, time.January, 28)}).RunDue(ctx)
	must(t, err)
	if sum.Started != 0 || sum.Skipped != 1 || fake.TotalPayouts() != 3 {
		t.Fatalf("summary = %+v, payouts = %d; want nothing new started", sum, fake.TotalPayouts())
	}
}

// Last month's leftover must not make this month's percentages bigger.
func TestLeftoverIsNotSplitAgain(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	r := &Runner{DB: db, Provider: fake}

	if _, err := (&Scheduler{Runner: r, Now: at(2026, time.December, 28)}).RunDue(ctx); err != nil {
		t.Fatal(err)
	}
	must(t, ledger.Add(ctx, db, f.collection, 60_000_000, "pay_in", "second-salary"))

	sum, err := (&Scheduler{Runner: r, Now: at(2027, time.January, 28)}).RunDue(ctx)
	must(t, err)
	if sum.Started != 1 {
		t.Fatalf("summary = %+v, want 1 split started", sum)
	}
	// 19M leftover + 60M salary - 41M sent = 38M. A split of the whole 79M balance would differ.
	if c := bal(t, db, f.collection); c != 38_000_000 {
		t.Fatalf("collection = %d, want 38000000", c)
	}
}

func TestSchedulerRetriesUnfinishedRuns(t *testing.T) {
	db := testDB(t)
	f := seed(t, db)
	fake := provider.NewFake()
	fake.Down = true
	s := &Scheduler{Runner: &Runner{DB: db, Provider: fake}, Now: at(2026, time.December, 28)}

	if _, err := s.RunDue(ctx); err != nil {
		t.Fatal(err)
	}
	if fake.TotalPayouts() != 0 {
		t.Fatal("nothing should have been sent while the provider is down")
	}

	fake.Down = false
	sum, err := s.RunDue(ctx)
	must(t, err)
	if sum.Retried != 1 || fake.TotalPayouts() != 3 {
		t.Fatalf("summary = %+v, payouts = %d; want 1 retried and 3 sent", sum, fake.TotalPayouts())
	}
	var status string
	must(t, db.QueryRow(`SELECT status FROM split_runs WHERE user_id = $1`, f.userID).Scan(&status))
	if status != "completed" {
		t.Fatalf("status = %s, want completed", status)
	}
}
