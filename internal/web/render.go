package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cinema/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

var pages = []string{"home", "history", "edit", "login", "register", "invite", "error", "add"}

var templateFuncs = template.FuncMap{
	"initial": func(s string) string {
		for _, r := range strings.TrimSpace(s) {
			return strings.ToUpper(string(r))
		}
		return "?"
	},
	"pct": func(a, b int) int {
		if b == 0 {
			return 0
		}
		return a * 100 / b
	},
}

func (s *Server) parseTemplates() error {
	s.tmpl = make(map[string]*template.Template, len(pages))
	for _, page := range pages {
		t, err := template.New("layout").Funcs(templateFuncs).ParseFS(templateFS,
			"templates/layout.html", "templates/partials.html", "templates/"+page+".html")
		if err != nil {
			return fmt.Errorf("web: parse templates for %s: %w", page, err)
		}
		s.tmpl[page] = t
	}
	return nil
}

func assetVersion() string {
	h := sha256.New()
	entries, err := staticFS.ReadDir("static")
	if err != nil {
		return "1"
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := staticFS.ReadFile("static/" + e.Name())
		if err != nil {
			continue
		}
		h.Write([]byte(e.Name()))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// baseView is shared by every rendered page (header bar, CSRF, user context).
type baseView struct {
	Title         string
	BodyClass     string
	AssetVersion  string
	CSRF          string
	TMDBKey       string
	MockMode      bool
	Today         string
	Me            *store.User
	Partner       *store.User
	MovieCount    int
	DeletedCount  int
	Flash         string
	Error         string
	Space         *store.Space
	InvitePending bool
	InviteExpires string
	Members       []store.User
}

type movieView struct {
	ID             int64
	Title          string
	YearText       string
	Director       string
	WatchedOn      string
	WatchedOnCN    string
	WatchedOnShort string
	HasPoster      bool
	Poster400      string
	Poster800      string
	Initial        string
	UpdatedTag     int64
}

type commentView struct {
	ID         int64
	Body       string
	AuthorName string
	Initial    string
	IsMine     bool
	TimeText   string
	ISO        string
}

type weekGroup struct {
	Label  string
	Range  string
	Movies []movieView
}

type homeView struct {
	*baseView
	Movies   []movieView
	Current  *movieView
	Comments []commentView
}

type historyView struct {
	*baseView
	Groups []weekGroup
	Trash  bool
}

type editView struct {
	*baseView
	Movie           *movieView
	Comments        []commentView
	DeletedComments []commentView
}

type inviteView struct {
	*baseView
	Code    string
	CodeExp string
}

type authView struct {
	*baseView
	Mode     string
	Next     string
	Username string
	Invite   string
}

type addView struct {
	*baseView
}

type errorView struct {
	*baseView
	Message string
}

func (s *Server) movieView(m store.Movie) movieView {
	v := movieView{
		ID:             m.ID,
		Title:          m.Title,
		Director:       m.Director,
		WatchedOn:      m.WatchedOn,
		WatchedOnCN:    cnDate(m.WatchedOn),
		WatchedOnShort: shortDate(m.WatchedOn),
		HasPoster:      m.Poster400 != "" || m.Poster800 != "",
		Initial:        initialRune(m.Title),
		UpdatedTag:     m.UpdatedAt.Unix(),
	}
	if m.Year != nil {
		v.YearText = strconv.Itoa(*m.Year)
	}
	v.Poster400 = s.posterURL(m, m.Poster400)
	v.Poster800 = s.posterURL(m, m.Poster800)
	if v.Poster800 == "" {
		v.Poster800 = v.Poster400
	}
	return v
}

func (s *Server) posterURL(m store.Movie, path string) string {
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://") {
		return path
	}
	return "/media/" + strings.TrimPrefix(path, "/") + "?v=" + strconv.FormatInt(m.UpdatedAt.Unix(), 10)
}

func (s *Server) commentViews(list []store.Comment, meID int64, loc *time.Location) []commentView {
	out := make([]commentView, 0, len(list))
	now := s.now().In(loc)
	for _, c := range list {
		t := c.CreatedAt.In(loc)
		text := t.Format("15:04")
		if t.Year() != now.Year() || t.YearDay() != now.YearDay() {
			text = t.Format("1月2日 15:04")
		}
		out = append(out, commentView{
			ID:         c.ID,
			Body:       c.Body,
			AuthorName: c.AuthorName,
			Initial:    initialRune(c.AuthorName),
			IsMine:     c.UserID == meID,
			TimeText:   text,
			ISO:        c.CreatedAt.Format(time.RFC3339),
		})
	}
	return out
}

func groupByWeek(movies []movieView, loc *time.Location) []weekGroup {
	groups := make([]weekGroup, 0, len(movies)/2+1)
	var lastKey string
	for _, m := range movies {
		t, err := time.ParseInLocation("2006-01-02", m.WatchedOn, loc)
		if err != nil {
			continue
		}
		isoYear, isoWeek := t.ISOWeek()
		key := fmt.Sprintf("%d-%02d", isoYear, isoWeek)
		if key != lastKey {
			// Monday of the ISO week containing t.
			offset := (int(t.Weekday()) + 6) % 7
			monday := t.AddDate(0, 0, -offset)
			sunday := monday.AddDate(0, 0, 6)
			groups = append(groups, weekGroup{
				Label: fmt.Sprintf("%d 年第 %d 周", isoYear, isoWeek),
				Range: fmt.Sprintf("%s – %s", monday.Format("01.02"), sunday.Format("01.02")),
			})
			lastKey = key
		}
		g := &groups[len(groups)-1]
		g.Movies = append(g.Movies, m)
	}
	return groups
}

func cnDate(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return fmt.Sprintf("%d年%d月%d日", t.Year(), int(t.Month()), t.Day())
}

func shortDate(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return fmt.Sprintf("%d.%d", int(t.Month()), t.Day())
}

func initialRune(s string) string {
	for _, r := range strings.TrimSpace(s) {
		return strings.ToUpper(string(r))
	}
	return "?"
}

func (s *Server) render(w http.ResponseWriter, page string, status int, data any) {
	t, ok := s.tmpl[page]
	if !ok {
		s.log.Error("missing template", "page", page)
		http.Error(w, "内部错误", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		s.log.Error("render template", "page", page, "err", err)
		http.Error(w, "内部错误", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// base assembles the header data; it returns an error only for DB failures.
func (s *Server) base(w http.ResponseWriter, r *http.Request, title, bodyClass string) (*baseView, error) {
	b := &baseView{
		Title:        title,
		BodyClass:    bodyClass,
		AssetVersion: s.assetVersion,
		CSRF:         csrfFromContext(r.Context()),
		TMDBKey:      s.cfg.TMDBAPIKey,
		MockMode:     s.cfg.MockSearch(),
		Today:        s.now().In(s.cfg.Location).Format("2006-01-02"),
		Flash:        s.popFlash(w, r),
	}
	u := userFromContext(r.Context())
	if u == nil {
		return b, nil
	}
	b.Me = u
	members, err := s.store.Members(r.Context(), u.SpaceID)
	if err != nil {
		return nil, err
	}
	b.Members = members
	for i := range members {
		if members[i].ID != u.ID {
			b.Partner = &members[i]
			break
		}
	}
	count, err := s.store.CountMovies(r.Context(), u.SpaceID)
	if err != nil {
		return nil, err
	}
	b.MovieCount = count
	deleted, err := s.store.CountDeletedMovies(r.Context(), u.SpaceID)
	if err != nil {
		return nil, err
	}
	b.DeletedCount = deleted
	return b, nil
}

func (s *Server) baseOrFail(w http.ResponseWriter, r *http.Request, title, bodyClass string) (*baseView, bool) {
	b, err := s.base(w, r, title, bodyClass)
	if err != nil {
		s.log.Error("build page", "path", r.URL.Path, "err", err)
		http.Error(w, "页面加载失败，请稍后重试", http.StatusInternalServerError)
		return nil, false
	}
	return b, true
}

// renderError renders the shared error page; falls back to plain text.
func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, message string) {
	b, err := s.base(w, r, "出错了 · 双人观影", "page-error")
	if err != nil {
		http.Error(w, message, status)
		return
	}
	b.Error = message
	s.render(w, "error", status, &errorView{baseView: b, Message: message})
}
