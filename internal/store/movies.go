package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const movieColumns = `id, space_id, title, year, director, tmdb_id, poster_400, poster_800, poster_remote,
	watched_on, created_by, created_at, updated_at, deleted_at`

func scanMovie(row interface{ Scan(...any) error }) (Movie, error) {
	var (
		m        Movie
		year     sql.NullInt64
		director sql.NullString
		tmdb     sql.NullInt64
		p400     sql.NullString
		p800     sql.NullString
		remote   int
		created  string
		updated  string
		deleted  sql.NullString
	)
	if err := row.Scan(&m.ID, &m.SpaceID, &m.Title, &year, &director, &tmdb, &p400, &p800, &remote,
		&m.WatchedOn, &m.CreatedBy, &created, &updated, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Movie{}, ErrNotFound
		}
		return Movie{}, fmt.Errorf("store: scan movie: %w", err)
	}
	if year.Valid {
		v := int(year.Int64)
		m.Year = &v
	}
	m.Director = director.String
	if tmdb.Valid {
		v := tmdb.Int64
		m.TMDBID = &v
	}
	m.Poster400 = p400.String
	m.Poster800 = p800.String
	m.PosterRemote = remote != 0
	m.CreatedAt = parseTime(created)
	m.UpdatedAt = parseTime(updated)
	m.DeletedAt = nullTimePtr(deleted)
	return m, nil
}

func scanMovies(rows *sql.Rows) ([]Movie, error) {
	defer rows.Close()
	out := make([]Movie, 0, 16)
	for rows.Next() {
		m, err := scanMovie(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateMovie inserts a watched film and fills in the generated id.
func (s *Store) CreateMovie(ctx context.Context, m *Movie) error {
	now := time.Now().UTC()
	m.CreatedAt, m.UpdatedAt = now, now
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO movies (space_id, title, year, director, tmdb_id, poster_400, poster_800,
		 poster_remote, watched_on, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.SpaceID, m.Title, intOrNull(m.Year), stringOrNull(m.Director), int64OrNull(m.TMDBID),
		stringOrNull(m.Poster400), stringOrNull(m.Poster800), boolInt(m.PosterRemote),
		m.WatchedOn, m.CreatedBy, nowString(now), nowString(now))
	if err != nil {
		return fmt.Errorf("store: create movie: %w", err)
	}
	if m.ID, err = res.LastInsertId(); err != nil {
		return fmt.Errorf("store: create movie id: %w", err)
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// MovieByID loads a movie scoped to its space. Deleted rows are hidden unless
// includeDeleted is set (needed by restore).
func (s *Store) MovieByID(ctx context.Context, spaceID, id int64, includeDeleted bool) (Movie, error) {
	q := `SELECT ` + movieColumns + ` FROM movies WHERE id = ? AND space_id = ?`
	if !includeDeleted {
		q += ` AND deleted_at IS NULL`
	}
	return scanMovie(s.db.QueryRowContext(ctx, q, id, spaceID))
}

// ListMovies returns live or deleted movies, newest watch date first.
func (s *Store) ListMovies(ctx context.Context, spaceID int64, deleted bool) ([]Movie, error) {
	q := `SELECT ` + movieColumns + ` FROM movies WHERE space_id = ?`
	if deleted {
		q += ` AND deleted_at IS NOT NULL ORDER BY watched_on DESC, id DESC`
	} else {
		q += ` AND deleted_at IS NULL ORDER BY watched_on DESC, id DESC`
	}
	rows, err := s.db.QueryContext(ctx, q, spaceID)
	if err != nil {
		return nil, fmt.Errorf("store: list movies: %w", err)
	}
	return scanMovies(rows)
}

// CurrentMovie is the most recently watched live film of the space.
func (s *Store) CurrentMovie(ctx context.Context, spaceID int64) (Movie, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+movieColumns+` FROM movies
		 WHERE space_id = ? AND deleted_at IS NULL
		 ORDER BY watched_on DESC, id DESC LIMIT 1`, spaceID)
	return scanMovie(row)
}

// CountMovies powers the "已经一起看 N 场电影" counter.
func (s *Store) CountMovies(ctx context.Context, spaceID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM movies WHERE space_id = ? AND deleted_at IS NULL`, spaceID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count movies: %w", err)
	}
	return n, nil
}

// CountDeletedMovies counts the recycle bin (uses the soft-delete index).
func (s *Store) CountDeletedMovies(ctx context.Context, spaceID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM movies WHERE space_id = ? AND deleted_at IS NOT NULL`, spaceID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count deleted movies: %w", err)
	}
	return n, nil
}

// UpdateMovieMeta updates the editable text fields.
func (s *Store) UpdateMovieMeta(ctx context.Context, m *Movie) error {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`UPDATE movies SET title = ?, year = ?, director = ?, watched_on = ?, updated_at = ?
		 WHERE id = ? AND space_id = ? AND deleted_at IS NULL`,
		m.Title, intOrNull(m.Year), stringOrNull(m.Director), m.WatchedOn, nowString(now), m.ID, m.SpaceID)
	if err != nil {
		return fmt.Errorf("store: update movie: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrNotFound
	}
	m.UpdatedAt = now
	return nil
}

// UpdateMoviePoster swaps the poster references (local paths or remote URLs).
func (s *Store) UpdateMoviePoster(ctx context.Context, spaceID, id int64, p400, p800 string, remote bool) error {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`UPDATE movies SET poster_400 = ?, poster_800 = ?, poster_remote = ?, updated_at = ?
		 WHERE id = ? AND space_id = ? AND deleted_at IS NULL`,
		stringOrNull(p400), stringOrNull(p800), boolInt(remote), nowString(now), id, spaceID)
	if err != nil {
		return fmt.Errorf("store: update poster: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrNotFound
	}
	return nil
}

// SetMovieDeleted toggles the soft-delete flag.
func (s *Store) SetMovieDeleted(ctx context.Context, spaceID, id int64, deleted bool) error {
	now := time.Now().UTC()
	var deletedAt any
	where := `WHERE id = ? AND space_id = ? AND deleted_at IS NULL`
	if deleted {
		deletedAt = nowString(now)
	} else {
		where = `WHERE id = ? AND space_id = ? AND deleted_at IS NOT NULL`
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE movies SET deleted_at = ?, updated_at = ? `+where,
		deletedAt, nowString(now), id, spaceID)
	if err != nil {
		return fmt.Errorf("store: toggle movie delete: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrNotFound
	}
	return nil
}
