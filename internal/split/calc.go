package split

import "errors"

// Rule says how much one destination receives.
// A rule may use a fixed amount, a percentage, or both.
type Rule struct {
	RuleID      int64
	Fixed       int64 // kobo, 0 if unused
	BasisPoints int64 // 1000 = 10%, 0 if unused
}

// Part is what one rule receives from a given pay-in.
type Part struct {
	RuleID int64
	Amount int64 // kobo
}

var (
	ErrInvalidTotal = errors.New("pay-in must be greater than zero")
	ErrInvalidRule  = errors.New("rule has an invalid amount or percentage")
	ErrOverAllocate = errors.New("rules allocate more than the pay-in")
)

// Calculate returns what each rule receives and what is left over.
//
// Percentages are rounded DOWN to a whole kobo. The rounding dust, and any
// money not covered by a rule, stays in the collection account as leftover.
//
// Invariant, always true when err is nil:
//
//	sum(parts) + leftover == total
func Calculate(total int64, rules []Rule) (parts []Part, leftover int64, err error) {
	if total <= 0 {
		return nil, 0, ErrInvalidTotal
	}

	var allocated, totalBasisPoints int64
	parts = make([]Part, 0, len(rules))

	for _, r := range rules {
		if r.Fixed < 0 || r.BasisPoints < 0 || r.BasisPoints > 10000 || (r.Fixed == 0 && r.BasisPoints == 0) {
			return nil, 0, ErrInvalidRule
		}
		totalBasisPoints += r.BasisPoints

		amount := r.Fixed + total*r.BasisPoints/10000
		allocated += amount
		parts = append(parts, Part{RuleID: r.RuleID, Amount: amount})
	}

	if totalBasisPoints > 10000 || allocated > total {
		return nil, 0, ErrOverAllocate
	}
	return parts, total - allocated, nil
}
