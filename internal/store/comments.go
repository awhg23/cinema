package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const commentSelect = `SELECT c.id, c.movie_id, c.user_id, c.body, c.created_at, c.updated_at, c.deleted_at, u.display_name
	FROM comments c JOIN users u ON u.id = c.user_id`

func scanComment(row interface{ Scan(...any) error }) (Comment, error) {
	var (
		c       Comment
		created string
		updated string
		deleted sql.NullString
	)
	if err := row.Scan(&c.ID, &c.MovieID, &c.UserID, &c.Body, &created, &updated, &deleted, &c.AuthorName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Comment{}, ErrNotFound
		}
		return Comment{}, fmt.Errorf("store: scan comment: %w", err)
	}
	c.CreatedAt = parseTime(created)
	c.UpdatedAt = parseTime(updated)
	c.DeletedAt = nullTimePtr(deleted)
	return c, nil
}

// ListComments returns the chat of one movie in chronological order.
func (s *Store) ListComments(ctx context.Context, movieID int64, deleted bool) ([]Comment, error) {
	q := commentSelect + ` WHERE c.movie_id = ? AND c.deleted_at IS NULL ORDER BY c.created_at ASC, c.id ASC`
	if deleted {
		q = commentSelect + ` WHERE c.movie_id = ? AND c.deleted_at IS NOT NULL ORDER BY c.deleted_at DESC, c.id DESC`
	}
	rows, err := s.db.QueryContext(ctx, q, movieID)
	if err != nil {
		return nil, fmt.Errorf("store: list comments: %w", err)
	}
	defer rows.Close()
	out := make([]Comment, 0, 8)
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CommentByID loads one comment; includeDeleted is needed by restore.
func (s *Store) CommentByID(ctx context.Context, id int64, includeDeleted bool) (Comment, error) {
	q := commentSelect + ` WHERE c.id = ?`
	if !includeDeleted {
		q += ` AND c.deleted_at IS NULL`
	}
	return scanComment(s.db.QueryRowContext(ctx, q, id))
}

// CreateComment appends one short review.
func (s *Store) CreateComment(ctx context.Context, c *Comment) error {
	now := time.Now().UTC()
	c.CreatedAt, c.UpdatedAt = now, now
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO comments (movie_id, user_id, body, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		c.MovieID, c.UserID, c.Body, nowString(now), nowString(now))
	if err != nil {
		return fmt.Errorf("store: create comment: %w", err)
	}
	if c.ID, err = res.LastInsertId(); err != nil {
		return fmt.Errorf("store: create comment id: %w", err)
	}
	return nil
}

// UpdateCommentBody edits the text of a live comment.
func (s *Store) UpdateCommentBody(ctx context.Context, id int64, body string) error {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`UPDATE comments SET body = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		body, nowString(now), id)
	if err != nil {
		return fmt.Errorf("store: update comment: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrNotFound
	}
	return nil
}

// SetCommentDeleted toggles the soft-delete flag of a comment.
func (s *Store) SetCommentDeleted(ctx context.Context, id int64, deleted bool) error {
	now := time.Now().UTC()
	var deletedAt any
	where := `WHERE id = ? AND deleted_at IS NULL`
	if deleted {
		deletedAt = nowString(now)
	} else {
		where = `WHERE id = ? AND deleted_at IS NOT NULL`
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE comments SET deleted_at = ?, updated_at = ? `+where, deletedAt, nowString(now), id)
	if err != nil {
		return fmt.Errorf("store: toggle comment delete: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrNotFound
	}
	return nil
}
