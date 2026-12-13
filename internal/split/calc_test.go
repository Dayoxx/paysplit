package split

import (
	"errors"
	"math/rand"
	"testing"
)

func sum(parts []Part) int64 {
	var s int64
	for _, p := range parts {
		s += p.Amount
	}
	return s
}

// The example from the README: ₦600,000 (60,000,000 kobo).
func TestBriefExample(t *testing.T) {
	rules := []Rule{
		{RuleID: 1, BasisPoints: 1000}, // 10%
		{RuleID: 2, Fixed: 10_000_000}, // ₦100,000 to mother
		{RuleID: 3, Fixed: 5_000_000},  // ₦50,000 to brother
		{RuleID: 4, Fixed: 20_000_000}, // ₦200,000 to savings
	}
	parts, leftover, err := Calculate(60_000_000, rules)
	if err != nil {
		t.Fatal(err)
	}

	want := []int64{6_000_000, 10_000_000, 5_000_000, 20_000_000}
	for i, p := range parts {
		if p.Amount != want[i] {
			t.Errorf("rule %d = %d, want %d", p.RuleID, p.Amount, want[i])
		}
	}
	if leftover != 19_000_000 {
		t.Errorf("leftover = %d, want 19000000", leftover)
	}
	if sum(parts)+leftover != 60_000_000 {
		t.Error("parts + leftover does not equal the total")
	}
}

// ₦100,001 at 33.33% does not divide evenly. It rounds down and the dust stays as leftover.
func TestRoundingStaysInLeftover(t *testing.T) {
	parts, leftover, err := Calculate(10_000_100, []Rule{{RuleID: 1, BasisPoints: 3333}})
	if err != nil {
		t.Fatal(err)
	}
	if parts[0].Amount != 3_333_033 {
		t.Errorf("part = %d, want 3333033", parts[0].Amount)
	}
	if sum(parts)+leftover != 10_000_100 {
		t.Error("parts + leftover does not equal the total")
	}
}

func TestRejectsOverAllocation(t *testing.T) {
	_, _, err := Calculate(1_000_000, []Rule{{RuleID: 1, Fixed: 2_000_000}})
	if !errors.Is(err, ErrOverAllocate) {
		t.Errorf("err = %v, want ErrOverAllocate", err)
	}

	_, _, err = Calculate(1_000_000, []Rule{
		{RuleID: 1, BasisPoints: 6000},
		{RuleID: 2, BasisPoints: 5000}, // 110% in total
	})
	if !errors.Is(err, ErrOverAllocate) {
		t.Errorf("err = %v, want ErrOverAllocate", err)
	}
}

func TestRejectsInvalidInput(t *testing.T) {
	if _, _, err := Calculate(0, nil); !errors.Is(err, ErrInvalidTotal) {
		t.Errorf("zero total: err = %v, want ErrInvalidTotal", err)
	}
	bad := [][]Rule{
		{{RuleID: 1}},                     // no amount at all
		{{RuleID: 1, Fixed: -5}},          // negative
		{{RuleID: 1, BasisPoints: 10001}}, // over 100%
	}
	for _, rules := range bad {
		if _, _, err := Calculate(1_000_000, rules); !errors.Is(err, ErrInvalidRule) {
			t.Errorf("rules %+v: err = %v, want ErrInvalidRule", rules, err)
		}
	}
}

// The important one: for thousands of random pay-ins and rule sets,
// nothing is ever created or lost.
func TestNothingCreatedOrLost(t *testing.T) {
	rng := rand.New(rand.NewSource(1)) // fixed seed, so a failure is reproducible
	for i := 0; i < 5000; i++ {
		total := rng.Int63n(1_000_000_000) + 1

		var rules []Rule
		for j := 0; j < rng.Intn(5)+1; j++ {
			r := Rule{RuleID: int64(j)}
			if rng.Intn(2) == 0 {
				r.Fixed = rng.Int63n(total/4+1) + 1
			} else {
				r.BasisPoints = rng.Int63n(2000) + 1
			}
			rules = append(rules, r)
		}

		parts, leftover, err := Calculate(total, rules)
		if err != nil {
			continue // some random sets over-allocate; rejecting them is correct
		}
		if sum(parts)+leftover != total {
			t.Fatalf("total %d, rules %+v: parts %d + leftover %d != total", total, rules, sum(parts), leftover)
		}
		if leftover < 0 {
			t.Fatalf("negative leftover %d", leftover)
		}
	}
}
