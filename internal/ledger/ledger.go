package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// ErrDuplicate means this reference was already recorded. For a retry,
// that is good news: the money already moved, so do not move it again.
var (
	ErrDuplicate          = errors.New("ledger entry with this reference already exists")
	ErrInsufficientFunds = errors.New("Insufficient Funds")
	ErrInvalidAmount      = errors.New("Invalid amount")
)

type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type Entry struct {
	ID        int64
	AccountID int64
	Amount    int64 // kobo; credits positive, debits negative
	Kind      string
	Reference string
	CreatedAt time.Time
}

func Add(ctx context.Context, q Querier, accountID, amount int64, kind, reference string) error {
	if amount == 0 || reference == "" {
		return ErrInvalidAmount
	}
	_, err := q.ExecContext(ctx,
		`INSERT INTO ledger_entries (account_id, amount, kind, reference)
		 VALUES ($1, $2, $3, $4)`,
		accountID, amount, kind, reference)
	if isUniqueViolation(err) {
		return ErrDuplicate
	}
	return err
}

// Balance is the sum of every entry for the account.
func Balance(ctx context.Context, q Querier, accountID int64) (int64, error) {
	var total int64
	err := q.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(amount), 0) FROM ledger_entries WHERE account_id = $1`,
		accountID).Scan(&total)
	return total, err
}

// List returns the newest entries first.
func List(ctx context.Context, q Querier, accountID int64, limit int) ([]Entry, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, account_id, amount, kind, reference, created_at
		 FROM ledger_entries WHERE account_id = $1 ORDER BY id DESC LIMIT $2`,
		accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.AccountID, &e.Amount, &e.Kind, &e.Reference, &e.CreatedAt); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// Move takes money out of one account and puts the same amount into another.
// It writes two entries (a debit and a credit), so the total across all
// accounts never changes: nothing is created or lost.
//
// It must run inside a transaction. If it returns an error, the caller must
// roll the transaction back so neither entry is kept.
func Move(ctx context.Context, tx *sql.Tx, fromID, toID, amount int64, kind, reference string) error {
	if amount <= 0 || reference == "" {
		return ErrInvalidAmount
	}
	if fromID == toID {
		return errors.New("cannot move money to the same account")
	}

	// Lock the source account row. If two moves run at the same moment,
	// the second waits here, so both cannot spend the same money.
	var locked int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM accounts WHERE id = $1 FOR UPDATE`, fromID).Scan(&locked); err != nil {
		return fmt.Errorf("lock source account: %w", err)
	}

	// Retry check first: if this move already happened, say so.
	// Otherwise a retry could wrongly report "insufficient funds".
	var done bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM ledger_entries WHERE reference = $1)`,
		reference+":debit").Scan(&done); err != nil {
		return err
	}
	if done {
		return ErrDuplicate
	}

	balance, err := Balance(ctx, tx, fromID)
	if err != nil {
		return err
	}
	if balance < amount {
		return ErrInsufficientFunds
	}

	if err := Add(ctx, tx, fromID, -amount, kind, reference+":debit"); err != nil {
		return err
	}
	return Add(ctx, tx, toID, amount, kind, reference+":credit")
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
