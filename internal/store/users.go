package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const userColumns = `id, username, display_name, password_hash, space_id, created_at, updated_at, deleted_at`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var (
		u       User
		created string
		updated string
		deleted sql.NullString
	)
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.SpaceID, &created, &updated, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("store: scan user: %w", err)
	}
	u.CreatedAt = parseTime(created)
	u.UpdatedAt = parseTime(updated)
	u.DeletedAt = nullTimePtr(deleted)
	return u, nil
}

// NormalizeUsernameKey produces the case-insensitive uniqueness key.
func NormalizeUsernameKey(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// CreateUser inserts a user that already carries a SpaceID.
func (s *Store) CreateUser(ctx context.Context, u *User) error {
	now := time.Now().UTC()
	u.CreatedAt, u.UpdatedAt = now, now
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (username, username_key, display_name, password_hash, space_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.Username, NormalizeUsernameKey(u.Username), u.DisplayName, u.PasswordHash, u.SpaceID,
		nowString(now), nowString(now))
	if err != nil {
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return fmt.Errorf("store: create user: %w", err)
	}
	u.ID, err = res.LastInsertId()
	if err != nil {
		return fmt.Errorf("store: create user id: %w", err)
	}
	return nil
}

// UserByUsername looks a live user up by the case-insensitive key.
func (s *Store) UserByUsername(ctx context.Context, username string) (User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE username_key = ? AND deleted_at IS NULL`,
		NormalizeUsernameKey(username))
	return scanUser(row)
}

// UserByID loads a live user by primary key.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE id = ? AND deleted_at IS NULL`, id)
	return scanUser(row)
}

// Members returns the live members of a space ordered by id (creator first).
func (s *Store) Members(ctx context.Context, spaceID int64) ([]User, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE space_id = ? AND deleted_at IS NULL ORDER BY id ASC`, spaceID)
	if err != nil {
		return nil, fmt.Errorf("store: members: %w", err)
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountMembers is used to enforce the two-person limit.
func (s *Store) CountMembers(ctx context.Context, spaceID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM users WHERE space_id = ? AND deleted_at IS NULL`, spaceID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count members: %w", err)
	}
	return n, nil
}
