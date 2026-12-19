// Package provider is the only code that talks to the payment provider.
// The rest of the app depends on this small interface, never on HePaid directly.
package provider

import (
	"context"
	"errors"
)

type Status string

const (
	StatusSuccess  Status = "success"
	StatusPending  Status = "pending"
	StatusFailed   Status = "failed"
	StatusReversed Status = "reversed" // the bank returned the money after it was sent
)

// ErrNotFound means the provider has no transfer with that reference.
var ErrNotFound = errors.New("transfer not found at provider")

type TransferRequest struct {
	Reference     string // our unique reference for this payment
	Amount        int64  // kobo
	BankCode      string
	AccountNumber string
	AccountName   string
}

type TransferResult struct {
	Status            Status
	ProviderReference string
	FailureReason     string
}

// Provider contract:
//   - Transfer returns an error ONLY when the outcome is unknown (timeout, network
//     failure). A definite refusal is a result with StatusFailed and no error.
//   - GetTransfer looks a transfer up by OUR reference, or returns ErrNotFound.
type Provider interface {
	Transfer(ctx context.Context, req TransferRequest) (TransferResult, error)
	GetTransfer(ctx context.Context, reference string) (TransferResult, error)
}
