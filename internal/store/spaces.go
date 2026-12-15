package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const spaceColumns = `id, name, invite_code_hash, invite_expires_at, invite_used_at, invite_used_by, created_at, updated_at, deleted_at`

func scanSpace(row interface{ Scan(...any) error }) (Space, error) {
	var (
		sp      Space
		hash    sql.NullString
		expires sql.NullString
		usedAt  sql.NullString
		usedBy  sql.NullInt64
		created string
		updated string
		deleted sql.NullString
	)
	if err := row.Scan(&sp.ID, &sp.Name, &hash, &expires, &usedAt, &usedBy, &created, &updated, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Space{}, ErrNotFound
		}
		return Space{}, fmt.Errorf("store: scan space: %w", err)
	}
	sp.InviteHash = hash.String
	sp.InviteExpires = nullTimePtr(expires)
	sp.InviteUsedAt = nullTimePtr(usedAt)
	if usedBy.Valid {
		v := usedBy.Int64
		sp.InviteUsedBy = &v
	}
	sp.CreatedAt = parseTime(created)
	sp.UpdatedAt = parseTime(updated)
	sp.DeletedAt = nullTimePtr(deleted)
	return sp, nil
}

// SpaceByID loads a live space.
func (s *Store) SpaceByID(ctx context.Context, id int64) (Space, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+spaceColumns+` FROM spaces WHERE id = ? AND deleted_at IS NULL`, id)
	return scanSpace(row)
}

// CreateSpaceWithOwner atomically creates a space, its first member and the
// one-time invite code (only the hash is stored).
func (s *Store) CreateSpaceWithOwner(ctx context.Context, u *User, spaceName, inviteHash string, inviteExpires time.Time) error {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin register: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`INSERT INTO spaces (name, invite_code_hash, invite_expires_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)`,
		spaceName, inviteHash, nowString(inviteExpires), nowString(now), nowString(now))
	if err != nil {
		return fmt.Errorf("store: create space: %w", err)
	}
	spaceID, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("store: create space id: %w", err)
	}

	u.SpaceID = spaceID
	u.CreatedAt, u.UpdatedAt = now, now
	res, err = tx.ExecContext(ctx,
		`INSERT INTO users (username, username_key, display_name, password_hash, space_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.Username, NormalizeUsernameKey(u.Username), u.DisplayName, u.PasswordHash, spaceID,
		nowString(now), nowString(now))
	if err != nil {
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return fmt.Errorf("store: create owner: %w", err)
	}
	if u.ID, err = res.LastInsertId(); err != nil {
		return fmt.Errorf("store: owner id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit register: %w", err)
	}
	return nil
}

// JoinSpaceWithInvite validates a one-time invite and attaches the new user to
// the space. Everything happens in one immediate transaction so a code can
// never be redeemed twice.
func (s *Store) JoinSpaceWithInvite(ctx context.Context, u *User, inviteHash string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin join: %w", err)
	}
	defer tx.Rollback()

	var (
		spaceID int64
		expires sql.NullString
	)
	err = tx.QueryRowContext(ctx,
		`SELECT id, invite_expires_at FROM spaces
		 WHERE invite_code_hash = ? AND invite_used_at IS NULL AND deleted_at IS NULL`,
		inviteHash).Scan(&spaceID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInviteInvalid
	}
	if err != nil {
		return fmt.Errorf("store: lookup invite: %w", err)
	}
	exp := nullTimePtr(expires)
	if exp == nil || !exp.After(now) {
		return ErrInviteInvalid
	}

	var members int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM users WHERE space_id = ? AND deleted_at IS NULL`, spaceID).Scan(&members); err != nil {
		return fmt.Errorf("store: count members: %w", err)
	}
	if members >= 2 {
		return ErrSpaceFull
	}

	u.SpaceID = spaceID
	u.CreatedAt, u.UpdatedAt = now, now
	res, err := tx.ExecContext(ctx,
		`INSERT INTO users (username, username_key, display_name, password_hash, space_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.Username, NormalizeUsernameKey(u.Username), u.DisplayName, u.PasswordHash, spaceID,
		nowString(now), nowString(now))
	if err != nil {
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return fmt.Errorf("store: create member: %w", err)
	}
	if u.ID, err = res.LastInsertId(); err != nil {
		return fmt.Errorf("store: member id: %w", err)
	}

	res, err = tx.ExecContext(ctx,
		`UPDATE spaces SET invite_used_at = ?, invite_used_by = ?, updated_at = ?
		 WHERE id = ? AND invite_used_at IS NULL`,
		nowString(now), u.ID, nowString(now), spaceID)
	if err != nil {
		return fmt.Errorf("store: consume invite: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrInviteInvalid
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit join: %w", err)
	}
	return nil
}

// SetInvite issues a new one-time invite, replacing any previous code.
func (s *Store) SetInvite(ctx context.Context, spaceID int64, inviteHash string, expires time.Time) error {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`UPDATE spaces SET invite_code_hash = ?, invite_expires_at = ?, invite_used_at = NULL,
		 invite_used_by = NULL, updated_at = ?
		 WHERE id = ? AND deleted_at IS NULL`,
		inviteHash, nowString(expires), nowString(now), spaceID)
	if err != nil {
		return fmt.Errorf("store: set invite: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrNotFound
	}
	return nil
}
