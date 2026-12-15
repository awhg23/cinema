package store

import (
	"database/sql"
	"errors"
	"time"
)

// Sentinel errors surfaced to the HTTP layer.
var (
	ErrNotFound      = errors.New("store: not found")
	ErrConflict      = errors.New("store: conflict")
	ErrInviteInvalid = errors.New("store: invite invalid or expired")
	ErrSpaceFull     = errors.New("store: space already has two members")
)

const timeLayout = time.RFC3339Nano

// User is a member of a space. SpaceID is nullable only transiently (never in
// practice: registration assigns a space in the same transaction).
type User struct {
	ID           int64
	Username     string
	DisplayName  string
	PasswordHash string
	SpaceID      int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeletedAt    *time.Time
}

// Space is the fixed two-person shared room.
type Space struct {
	ID            int64
	Name          string
	InviteHash    string
	InviteExpires *time.Time
	InviteUsedAt  *time.Time
	InviteUsedBy  *int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
	DeletedAt     *time.Time
}

// Movie is one watched film, with an optional poster in two widths. When
// PosterRemote is true the poster columns hold absolute image URLs and the
// browser loads them directly (CORS degradation path).
type Movie struct {
	ID           int64
	SpaceID      int64
	Title        string
	Year         *int
	Director     string
	TMDBID       *int64
	Poster400    string
	Poster800    string
	PosterRemote bool
	WatchedOn    string // YYYY-MM-DD
	CreatedBy    int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeletedAt    *time.Time
}

// Comment is a short review attached to a movie and its author.
type Comment struct {
	ID         int64
	MovieID    int64
	UserID     int64
	Body       string
	AuthorName string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	DeletedAt  *time.Time
}

// Session is a server-side session record; only the SHA-256 of the cookie
// value is persisted.
type Session struct {
	ID        int64
	TokenHash string
	UserID    int64
	IP        string
	UserAgent string
	CreatedAt time.Time
	ExpiresAt time.Time
}

func nowString(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(s string) time.Time {
	t, err := time.Parse(timeLayout, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func nullTimePtr(ns sql.NullString) *time.Time {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	t := parseTime(ns.String)
	if t.IsZero() {
		return nil
	}
	return &t
}

func timePtrValue(p *time.Time) any {
	if p == nil {
		return nil
	}
	return nowString(*p)
}

func stringOrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func intOrNull(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

func int64OrNull(n *int64) any {
	if n == nil {
		return nil
	}
	return *n
}
