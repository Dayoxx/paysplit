// Package kyc tracks whether a user has verified their identity.
// The BVN is passed to the verifier and then forgotten: it is never stored or logged.
package kyc

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	StatusNotStarted = "not_started"
	StatusPending    = "pending" // BVN matched, liveness check still to do
	StatusVerified   = "verified"
	StatusFailed     = "failed"
)

var (
	ErrAlreadyVerified = errors.New("identity already verified")
	ErrNotConfigured   = errors.New("identity verification is not configured")
)

// ValidationError carries a message that is safe to show to the user.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

type BVNRequest struct {
	IDNumber    string
	FirstName   string
	LastName    string
	DateOfBirth string // YYYY-MM-DD
}

// Result is what a verifier reports back.
type Result struct {
	Matched   bool
	Reference string // the provider's reference for this check
}

// Verifier checks a BVN against a person's details. Bytid is one implementation,
// a fake in the tests is another.
type Verifier interface {
	VerifyBVN(ctx context.Context, req BVNRequest) (Result, error)
}

type Record struct {
	Status     string
	IDType     string
	VerifiedAt *time.Time
}

type Service struct {
	DB       *sql.DB
	Verifier Verifier
}

var (
	elevenDigits = regexp.MustCompile(`^[0-9]{11}$`)
	namePattern  = regexp.MustCompile(`^\p{L}[\p{L} '\-]{0,59}$`)
)

// Get returns the user's current KYC record.
func (s *Service) Get(ctx context.Context, userID int64) (Record, error) {
	var r Record
	var idType sql.NullString
	var verifiedAt sql.NullTime
	err := s.DB.QueryRowContext(ctx,
		`SELECT status, id_type, verified_at FROM kyc WHERE user_id = $1`, userID,
	).Scan(&r.Status, &idType, &verifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{Status: StatusNotStarted}, nil
	}
	if err != nil {
		return Record{}, err
	}
	r.IDType = idType.String
	if verifiedAt.Valid {
		t := verifiedAt.Time
		r.VerifiedAt = &t
	}
	return r, nil
}

func validate(idNumber, firstName, lastName, dob string) (BVNRequest, error) {
	id := strings.ReplaceAll(strings.TrimSpace(idNumber), " ", "")
	first, last := strings.TrimSpace(firstName), strings.TrimSpace(lastName)

	if !elevenDigits.MatchString(id) {
		return BVNRequest{}, ValidationError{"Your BVN must be exactly 11 digits."}
	}
	if !namePattern.MatchString(first) || !namePattern.MatchString(last) {
		return BVNRequest{}, ValidationError{"Please enter your first and last name as they appear on your BVN."}
	}
	d, err := time.Parse("2006-01-02", strings.TrimSpace(dob))
	if err != nil || d.After(time.Now()) || d.Year() < 1900 {
		return BVNRequest{}, ValidationError{"Please enter a valid date of birth."}
	}
	return BVNRequest{IDNumber: id, FirstName: first, LastName: last, DateOfBirth: d.Format("2006-01-02")}, nil
}

// SubmitID validates the details, checks the BVN with the verifier and records the outcome.
// If the verifier cannot give a clear answer, the status is left unchanged and an error is returned.
func (s *Service) SubmitID(ctx context.Context, userID int64, idNumber, firstName, lastName, dob string) error {
	req, err := validate(idNumber, firstName, lastName, dob)
	if err != nil {
		return err
	}
	if s.Verifier == nil {
		return ErrNotConfigured
	}

	current, err := s.Get(ctx, userID)
	if err != nil {
		return err
	}
	if current.Status == StatusVerified {
		return ErrAlreadyVerified
	}

	res, err := s.Verifier.VerifyBVN(ctx, req)
	if err != nil {
		return err // outcome unknown: leave the status as it was
	}

	status := StatusFailed
	if res.Matched {
		status = StatusPending
	}
	result, err := s.DB.ExecContext(ctx,
		`UPDATE kyc
		 SET status = $2, id_type = 'BVN', provider_reference = NULLIF($3, ''), updated_at = now()
		 WHERE user_id = $1 AND status <> 'verified'`,
		userID, status, res.Reference)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return errors.New("kyc record not found for user")
	}
	return nil
}
