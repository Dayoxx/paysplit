package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var ErrInvalidResetToken = errors.New("this reset link is invalid or has expired")

const (
	resetTTL         = 30 * time.Minute
	maxResetsPerHour = 3
)

// The token is hashed with a "reset:" prefix, so a reset token can never be used as a session token.
func (s *Service) hashReset(token string) string { return s.hashToken("reset:" + token) }

// CreateResetToken makes a one-time token for the account with this email. If there is no
// such account, or too many links were requested lately, it returns an empty token and no
// error, so callers answer the same way every time.
func (s *Service) CreateResetToken(ctx context.Context, email string) (token, to string, err error) {
	email = strings.ToLower(strings.TrimSpace(email))

	var userID int64
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}

	s.DB.ExecContext(ctx, `DELETE FROM password_resets WHERE expires_at < now() - interval '1 day'`)

	var recent int
	if err := s.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM password_resets WHERE user_id = $1 AND created_at > now() - interval '1 hour'`,
		userID).Scan(&recent); err != nil {
		return "", "", err
	}
	if recent >= maxResetsPerHour {
		return "", "", nil
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)

	_, err = s.DB.ExecContext(ctx,
		`INSERT INTO password_resets (token_hash, user_id, expires_at)
		 VALUES ($1, $2, now() + make_interval(secs => $3))`,
		s.hashReset(token), userID, resetTTL.Seconds())
	if err != nil {
		return "", "", err
	}
	return token, email, nil
}

// ResetTokenValid says whether a token can still be used.
func (s *Service) ResetTokenValid(ctx context.Context, token string) bool {
	var ok bool
	err := s.DB.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM password_resets
		                WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now())`,
		s.hashReset(token)).Scan(&ok)
	return err == nil && ok
}

// ResetPassword sets a new password, uses the token up, and logs the account out everywhere.
// It returns the account's email address. The password is checked BEFORE the token is
// used, so a too-short password does not waste the link.
func (s *Service) ResetPassword(ctx context.Context, token, newPassword string) (string, error) {
	if len(newPassword) < 8 {
		return "", ValidationError{"Your password must be at least 8 characters."}
	}
	if len(newPassword) > 72 { // bcrypt ignores everything after 72 bytes
		return "", ValidationError{"Your password must be 72 characters or fewer."}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	// Claim the token. Only one request can win, so a link works exactly once.
	var userID int64
	err = tx.QueryRowContext(ctx,
		`UPDATE password_resets SET used_at = now()
		 WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
		 RETURNING user_id`, s.hashReset(token)).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalidResetToken
	}
	if err != nil {
		return "", err
	}

	var email string
	if err := tx.QueryRowContext(ctx,
		`UPDATE users SET password_hash = $1 WHERE id = $2 RETURNING email`, string(hash), userID).Scan(&email); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
		return "", err
	}
	// Any other links requested earlier stop working too.
	if _, err := tx.ExecContext(ctx,
		`UPDATE password_resets SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return "", err
	}
	return email, tx.Commit()
}
