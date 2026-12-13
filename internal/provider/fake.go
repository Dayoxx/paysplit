package provider

import (
	"context"
	"errors"
	"sync"
)

// Fake is an in-memory provider for tests. It is deliberately NOT idempotent:
// sending the same reference twice pays twice. That way a test only passes
// if our own code prevents the double payment.
type Fake struct {
	mu      sync.Mutex
	results map[string]TransferResult
	payouts map[string]int

	RejectAccounts map[string]string // account number -> reason (a definite failure)
	Down           bool              // provider unreachable: nothing is recorded
	LoseResponses  bool              // payment goes through but the reply never arrives
}

func NewFake() *Fake {
	return &Fake{
		results:        map[string]TransferResult{},
		payouts:        map[string]int{},
		RejectAccounts: map[string]string{},
	}
}

func (f *Fake) Transfer(ctx context.Context, req TransferRequest) (TransferResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.Down {
		return TransferResult{}, errors.New("provider unreachable")
	}

	var res TransferResult
	if reason, rejected := f.RejectAccounts[req.AccountNumber]; rejected {
		res = TransferResult{Status: StatusFailed, FailureReason: reason}
	} else {
		f.payouts[req.Reference]++
		res = TransferResult{Status: StatusSuccess, ProviderReference: "fake-" + req.Reference}
	}
	f.results[req.Reference] = res

	if f.LoseResponses {
		return TransferResult{}, errors.New("connection lost before the response arrived")
	}
	return res, nil
}

func (f *Fake) GetTransfer(ctx context.Context, reference string) (TransferResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	res, ok := f.results[reference]
	if !ok {
		return TransferResult{}, ErrNotFound
	}
	return res, nil
}

// Payouts is how many times money actually left for this reference.
func (f *Fake) Payouts(reference string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.payouts[reference]
}

func (f *Fake) TotalPayouts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, n := range f.payouts {
		total += n
	}
	return total
}