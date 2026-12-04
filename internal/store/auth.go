package store

import (
	"context"
	"time"
)

// StoreRefreshToken persists the hash of a refresh token.
func (s *Store) StoreRefreshToken(ctx context.Context, hash, subject string, expires time.Time) error {
	_, err := s.Registry.ExecContext(ctx, `INSERT INTO refresh_tokens(token_hash, subject, expires_at, revoked_at, created_at)
		VALUES(?,?,?, '', ?)`, hash, subject, stamp(expires), stamp(s.now()))
	return err
}

// ConsumeRefreshToken atomically revokes a valid token and reports whether it
// was still usable. Rotation therefore makes the old token single-use.
func (s *Store) ConsumeRefreshToken(ctx context.Context, hash string) (bool, error) {
	res, err := s.Registry.ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at = ?
		WHERE token_hash = ? AND revoked_at = '' AND expires_at > ?`, stamp(s.now()), hash, stamp(s.now()))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RevokeRefreshToken revokes one token without requiring it to be live.
func (s *Store) RevokeRefreshToken(ctx context.Context, hash string) error {
	_, err := s.Registry.ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at = ? WHERE token_hash = ? AND revoked_at = ''`,
		stamp(s.now()), hash)
	return err
}

// PurgeExpiredRefreshTokens removes rows that can never be used again.
func (s *Store) PurgeExpiredRefreshTokens(ctx context.Context) {
	_, _ = s.Registry.ExecContext(ctx, `DELETE FROM refresh_tokens WHERE expires_at <= ? OR revoked_at != ''`, stamp(s.now()))
}
