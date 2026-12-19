// Package rules manages a user's split rules.
// Every query is scoped by user_id.
package rules

import (
	"context"
	"database/sql"
	"errors"
)

var (
	ErrOverAllocated = errors.New("percentages cannot add up to more than 100%")
	ErrNotFound      = errors.New("rule not found")
)

// ValidationError carries a message that is safe to show to the user.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

type Rule struct {
	ID          int64
	Name        string // the beneficiary's name, or "Savings wallet"
	ToSavings   bool
	Fixed       int64 // kobo
	BasisPoints int64 // 1000 = 10%
}

type Service struct{ DB *sql.DB }

// Add creates a rule. A rule needs a fixed amount, a percentage, or both.
// The percentages of all of a user's rules can never add up to more than 100%.
func (s *Service) Add(ctx context.Context, userID int64, toSavings bool, beneficiaryID, fixed, basisPoints int64) error {
	if fixed < 0 || basisPoints < 0 || basisPoints > 10000 {
		return ValidationError{"Amounts cannot be negative, and a percentage cannot be more than 100%."}
	}
	if fixed == 0 && basisPoints == 0 {
		return ValidationError{"Enter a fixed amount, a percentage, or both."}
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Lock the user's row, so two requests at the same moment cannot both
	// pass the 100% check below.
	var locked int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&locked); err != nil {
		return err
	}

	destination := "savings"
	var beneficiary any // stays nil, which is NULL in the database, for savings
	if !toSavings {
		destination = "beneficiary"
		var ok bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM beneficiaries WHERE id = $1 AND user_id = $2 AND active)`,
			beneficiaryID, userID).Scan(&ok); err != nil {
			return err
		}
		if !ok { // also what someone else's beneficiary looks like
			return ValidationError{"Please choose one of your own beneficiaries."}
		}
		beneficiary = beneficiaryID
	}

	var used int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(basis_points), 0) FROM rules WHERE user_id = $1`, userID).Scan(&used); err != nil {
		return err
	}
	if used+basisPoints > 10000 {
		return ErrOverAllocated
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO rules (user_id, destination, beneficiary_id, fixed_amount, basis_points)
		 VALUES ($1, $2, $3, $4, $5)`,
		userID, destination, beneficiary, fixed, basisPoints); err != nil {
		return err
	}
	return tx.Commit()
}

// List returns the user's rules in the order they were created.
func (s *Service) List(ctx context.Context, userID int64) ([]Rule, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT r.id, r.destination, COALESCE(b.name, ''), r.fixed_amount, r.basis_points
		 FROM rules r LEFT JOIN beneficiaries b ON b.id = r.beneficiary_id
		 WHERE r.user_id = $1 ORDER BY r.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Rule
	for rows.Next() {
		var r Rule
		var destination string
		if err := rows.Scan(&r.ID, &destination, &r.Name, &r.Fixed, &r.BasisPoints); err != nil {
			return nil, err
		}
		if destination == "savings" {
			r.ToSavings, r.Name = true, "Savings wallet"
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Delete removes one of the user's rules. Someone else's rule looks like it does not exist.
func (s *Service) Delete(ctx context.Context, userID, ruleID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM rules WHERE id = $1 AND user_id = $2`, ruleID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
