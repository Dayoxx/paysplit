package provider

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Simulator is a stand-in for a payment provider, for development and demos when
// no real sandbox is reachable. It is NOT a real integration: no money moves anywhere,
// and the app should say so on screen.
//
// Like a real provider it is idempotent: the same reference always returns the same transfer.
type Simulator struct {
	DB            *sql.DB
	ProcessingFor time.Duration // how long a "98" transfer stays Processing; 20s if zero
}

func (s *Simulator) Transfer(ctx context.Context, req TransferRequest) (TransferResult, error) {
	status, reason := "Succeeded", ""
	switch {
	case strings.HasSuffix(req.AccountNumber, "99"):
		status, reason = "Failed", "Account closed (simulated)"
	case strings.HasSuffix(req.AccountNumber, "98"):
		status = "Processing"
	}
	// DO NOTHING on a repeat, so the first outcome stands.
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO simulated_transfers (reference, amount, account_number, status, failure_reason)
		 VALUES ($1, $2, $3, $4, NULLIF($5, ''))
		 ON CONFLICT (reference) DO NOTHING`,
		req.Reference, req.Amount, req.AccountNumber, status, reason)
	if err != nil {
		return TransferResult{}, err
	}
	return s.GetTransfer(ctx, req.Reference)
}

func (s *Simulator) GetTransfer(ctx context.Context, reference string) (TransferResult, error) {
	var status string
	var reason sql.NullString
	var created time.Time
	err := s.DB.QueryRowContext(ctx,
		`SELECT status, failure_reason, created_at FROM simulated_transfers WHERE reference = $1`,
		reference).Scan(&status, &reason, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return TransferResult{}, ErrNotFound
	}
	if err != nil {
		return TransferResult{}, err
	}

	wait := s.ProcessingFor
	if wait == 0 {
		wait = 20 * time.Second
	}
	if status == "Processing" && time.Since(created) >= wait {
		status = "Succeeded"
		if _, err := s.DB.ExecContext(ctx,
			`UPDATE simulated_transfers SET status = 'Succeeded' WHERE reference = $1`, reference); err != nil {
			return TransferResult{}, err
		}
	}

	res := TransferResult{ProviderReference: "sim-" + reference, FailureReason: reason.String}
	switch status {
	case "Succeeded":
		res.Status = StatusSuccess
	case "Failed":
		res.Status = StatusFailed
	default:
		res.Status = StatusPending
	}
	return res, nil
}
