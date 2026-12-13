// Package auth handles signup, login and sessions.
// Passwords are stored only as bcrypt hashes, never in plain text.
package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrEmailTaken         = errors.New("an account with this email already exists")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrNoSession          = errors.New("no valid session")
)

// ValidationError carries a message that is safe to show to the user.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

type User struct {
	ID       int64
	Email    string
	FullName string
}

type Service struct {
	DB         *sql.DB
	Secret     []byte        // keys the session-token hash (SESSION_SECRET)
	SessionTTL time.Duration // how long a login lasts; 7 days if zero
}

// Signup validates the input, then creates the user, their KYC record and
// their two accounts in ONE transaction: all of it happens or none of it.
func (s *Service) Signup(ctx context.Context, email, password, fullName string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	fullName = strings.TrimSpace(fullName)
	if err := validate(email, password, fullName); err != nil {
		return User{}, err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return User{}, err
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	u := User{Email: email, FullName: fullName}
	err = tx.QueryRowContext(ctx,
		`INSERT INTO users (email, password_hash, full_name) VALUES ($1, $2, $3) RETURNING id`,
		email, string(hash), fullName).Scan(&u.ID)
	if isUniqueViolation(err) {
		return User{}, ErrEmailTaken
	}
	if err != nil {
		return User{}, err
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO kyc (user_id) VALUES ($1)`, u.ID); err != nil {
		return User{}, err
	}
	for _, kind := range []string{"collection", "savings"} {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO accounts (user_id, type) VALUES ($1, $2)`, u.ID, kind); err != nil {
			return User{}, err
		}
	}
	return u, tx.Commit()
}

// A throwaway hash. When an email is unknown we still run a bcrypt comparison,
// so "no such user" and "wrong password" take the same time and look the same.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcrypt.DefaultCost)

// Login checks the credentials. Both failure cases return the same error on purpose.
func (s *Service) Login(ctx context.Context, email, password string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))

	var u User
	var hash string
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, email, full_name, password_hash FROM users WHERE email = $1`, email,
	).Scan(&u.ID, &u.Email, &u.FullName, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return User{}, ErrInvalidCredentials
	}
	return u, nil
}

func validate(email, password, fullName string) error {
	if fullName == "" || len(fullName) > 100 {
		return ValidationError{"Please enter your full name."}
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 254 {
		return ValidationError{"Please enter a valid email address."}
	}
	if len(password) < 8 {
		return ValidationError{"Your password must be at least 8 characters."}
	}
	if len(password) > 72 { // bcrypt ignores everything after 72 bytes
		return ValidationError{"Your password must be 72 characters or fewer."}
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
