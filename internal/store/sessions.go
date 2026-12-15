package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CreateSession stores a new session. tokenHash is the SHA-256 hex digest of
// the cookie value; the plaintext token never touches the database.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, ip, userAgent string, expires time.Time) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, ip, user_agent, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		tokenHash, userID, stringOrNull(ip), stringOrNull(userAgent), nowString(now), nowString(expires))
	if err != nil {
		return fmt.Errorf("store: create session: %w", err)
	}
	return nil
}

// SessionByTokenHash returns a session that is still valid at now.
func (s *Store) SessionByTokenHash(ctx context.Context, tokenHash string, now time.Time) (Session, error) {
	var (
		sess    Session
		ip      sql.NullString
		ua      sql.NullString
		created string
		expires string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, token_hash, user_id, ip, user_agent, created_at, expires_at
		 FROM sessions WHERE token_hash = ? AND expires_at > ?`,
		tokenHash, nowString(now)).Scan(&sess.ID, &sess.TokenHash, &sess.UserID, &ip, &ua, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("store: load session: %w", err)
	}
	sess.IP = ip.String
	sess.UserAgent = ua.String
	sess.CreatedAt = parseTime(created)
	sess.ExpiresAt = parseTime(expires)
	return sess, nil
}

// DeleteSession removes one session (logout).
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteExpiredSessions is called periodically by the server.
func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, nowString(now))
	if err != nil {
		return 0, fmt.Errorf("store: delete expired sessions: %w", err)
	}
	return res.RowsAffected()
}
