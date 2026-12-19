// Package beneficiary manages the people a user sends part of their salary to.
// Every query is scoped by user_id, so one user can never see or change another's list.
package beneficiary

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

var (
	ErrDuplicate = errors.New("this beneficiary is already in your list")
	ErrInUse     = errors.New("a split rule uses this beneficiary")
	ErrNotFound  = errors.New("beneficiary not found")
)

// ValidationError carries a message that is safe to show to the user.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

type Beneficiary struct {
	ID            int64
	Name          string
	BankCode      string
	AccountNumber string
	Masked        string // ******6789, for display
}

type Service struct{ DB *sql.DB }

var (
	namePattern     = regexp.MustCompile(`^\p{L}[\p{L} .'\-]{1,99}$`)
	bankCodePattern = regexp.MustCompile(`^[0-9]{3,6}$`)
	accountPattern  = regexp.MustCompile(`^[0-9]{10}$`)
)

// Add saves a beneficiary and returns its id. Adding someone who was removed
// earlier brings them back instead of failing.
func (s *Service) Add(ctx context.Context, userID int64, name, bankCode, accountNumber string) (int64, error) {
	name = strings.Join(strings.Fields(name), " ")
	bankCode = strings.TrimSpace(bankCode)
	accountNumber = strings.TrimSpace(accountNumber)

	if !namePattern.MatchString(name) {
		return 0, ValidationError{"Please enter the account name (2 to 100 letters)."}
	}
	if !bankCodePattern.MatchString(bankCode) {
		return 0, ValidationError{"Please enter a valid bank code (3 to 6 digits)."}
	}
	if !accountPattern.MatchString(accountNumber) {
		return 0, ValidationError{"Account numbers are exactly 10 digits."}
	}

	var id int64
	err := s.DB.QueryRowContext(ctx,
		`INSERT INTO beneficiaries (user_id, name, bank_code, account_number)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (user_id, bank_code, account_number)
		 DO UPDATE SET active = true, name = EXCLUDED.name
		 WHERE beneficiaries.active = false
		 RETURNING id`,
		userID, name, bankCode, accountNumber).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) { // the row exists and is already active
		return 0, ErrDuplicate
	}
	return id, err
}

// List returns the user's active beneficiaries.
func (s *Service) List(ctx context.Context, userID int64) ([]Beneficiary, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, name, bank_code, account_number
		 FROM beneficiaries WHERE user_id = $1 AND active ORDER BY name, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Beneficiary
	for rows.Next() {
		var b Beneficiary
		if err := rows.Scan(&b.ID, &b.Name, &b.BankCode, &b.AccountNumber); err != nil {
			return nil, err
		}
		b.Masked = "******" + b.AccountNumber[len(b.AccountNumber)-4:]
		out = append(out, b)
	}
	return out, rows.Err()
}

// Archive removes a beneficiary from the list. It is archived, not deleted,
// because past transfers still point at it. It refuses while a split rule uses it,
// since that would break the next run.
func (s *Service) Archive(ctx context.Context, userID, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Lock the row, so a rule cannot be added to it while we check.
	var active bool
	err = tx.QueryRowContext(ctx,
		`SELECT active FROM beneficiaries WHERE id = $1 AND user_id = $2 FOR UPDATE`, id, userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound // also what another user's id looks like
	}
	if err != nil {
		return err
	}
	if !active {
		return nil
	}

	var rules int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM rules WHERE beneficiary_id = $1`, id).Scan(&rules); err != nil {
		return err
	}
	if rules > 0 {
		return ErrInUse
	}
	if _, err := tx.ExecContext(ctx, `UPDATE beneficiaries SET active = false WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit()
}
