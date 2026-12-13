package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"
)

// The browser holds a random token. The database holds only a keyed hash of it,
// so a leaked database cannot be used to log in as anyone.
func (s *Service) hashToken(token string) string {
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write([]byte(token))
	return hex.EncodeToString(mac.Sum(nil))
}

// CreateSession starts a login session and returns the token to put in the cookie.
func (s *Service) CreateSession(ctx context.Context, userID int64) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)

	ttl := s.SessionTTL
	if ttl == 0 {
		ttl = 7 * 24 * time.Hour
	}
	expires := time.Now().Add(ttl)

	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		s.hashToken(token), userID, expires)
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// UserFromToken returns the logged-in user, or ErrNoSession if the token is
// unknown or expired.
func (s *Service) UserFromToken(ctx context.Context, token string) (User, error) {
	var u User
	err := s.DB.QueryRowContext(ctx,
		`SELECT u.id, u.email, u.full_name
		 FROM sessions se JOIN users u ON u.id = se.user_id
		 WHERE se.token_hash = $1 AND se.expires_at > now()`,
		s.hashToken(token)).Scan(&u.ID, &u.Email, &u.FullName)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNoSession
	}
	return u, err
}

// DeleteSession logs out: the token stops working immediately.
func (s *Service) DeleteSession(ctx context.Context, token string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = $1`, s.hashToken(token))
	return err
}
