package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"cinema/internal/auth"
	"cinema/internal/config"
	"cinema/internal/media"
	"cinema/internal/store"
)

const (
	sessionCookie = "cinema_sid"
	csrfCookie    = "cinema_csrf"
	flashCookie   = "cinema_flash"
	inviteCookie  = "cinema_invite"
)

type ctxKey int

const (
	ctxUser ctxKey = iota
	ctxSession
	ctxCSRF
)

// Server implements the whole HTTP surface of the app.
type Server struct {
	cfg          config.Config
	store        *store.Store
	media        *media.Processor
	log          *slog.Logger
	tmpl         map[string]*template.Template
	assets       map[string]asset
	limiter      *auth.Limiter
	authLimiter  *auth.Limiter
	dummyHash    string
	now          func() time.Time
	assetVersion string
}

// New wires the web layer together.
func New(cfg config.Config, st *store.Store, logger *slog.Logger) (*Server, error) {
	if logger == nil {
		logger = slog.Default()
	}
	proc, err := media.New(cfg.MediaDir, cfg.MaxUpload, cfg.PosterFormat)
	if err != nil {
		return nil, err
	}
	dummy, err := auth.HashPassword("timing-equalizer-not-a-real-password")
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:          cfg,
		store:        st,
		media:        proc,
		log:          logger,
		limiter:      auth.NewLimiter(cfg.RateBurst, cfg.RateEvery),
		authLimiter:  auth.NewLimiter(cfg.AuthBurst, cfg.AuthEvery),
		dummyHash:    dummy,
		now:          time.Now,
		assetVersion: assetVersion(),
	}
	if err := s.parseTemplates(); err != nil {
		return nil, err
	}
	if err := s.loadAssets(); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler builds the middleware chain around the router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("GET /register", s.handleRegisterPage)
	mux.HandleFunc("POST /register", s.handleRegister)
	mux.HandleFunc("POST /logout", s.handleLogout)

	mux.HandleFunc("GET /", s.handleHome)
	mux.HandleFunc("GET /history", s.handleHistory)
	mux.HandleFunc("GET /movies/new", s.handleAddPage)
	mux.HandleFunc("POST /movies", s.handleCreateMovie)
	mux.HandleFunc("GET /movies/{id}/edit", s.handleEditPage)
	mux.HandleFunc("POST /movies/{id}", s.handleUpdateMovie)
	mux.HandleFunc("POST /movies/{id}/delete", s.handleDeleteMovie)
	mux.HandleFunc("POST /movies/{id}/restore", s.handleRestoreMovie)
	mux.HandleFunc("POST /movies/{id}/comments", s.handleCreateComment)
	mux.HandleFunc("POST /comments/{id}", s.handleUpdateComment)
	mux.HandleFunc("POST /comments/{id}/delete", s.handleDeleteComment)
	mux.HandleFunc("POST /comments/{id}/restore", s.handleRestoreComment)

	mux.HandleFunc("GET /invite", s.handleInvitePage)
	mux.HandleFunc("POST /invite", s.handleGenerateInvite)

	mux.HandleFunc("GET /static/", s.handleStatic)
	mux.HandleFunc("GET /media/{dir}/{file}", s.handleMedia)

	var h http.Handler = mux
	h = s.withCSRF(h)
	h = s.withSession(h)
	h = s.withRateLimit(h)
	h = withGzip(h)
	h = securityHeaders(h)
	h = s.withLogging(h)
	h = withRecover(s.log, h)
	return h
}

// RunMaintenance deletes expired sessions until ctx is cancelled.
func (s *Server) RunMaintenance(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := s.store.DeleteExpiredSessions(ctx, s.now())
			if err != nil {
				s.log.Warn("session cleanup failed", "err", err)
				continue
			}
			if n > 0 {
				s.log.Info("expired sessions removed", "count", n)
			}
		}
	}
}

// ---- context helpers -------------------------------------------------------

func userFromContext(ctx context.Context) *store.User {
	u, _ := ctx.Value(ctxUser).(*store.User)
	return u
}

func sessionHashFromContext(ctx context.Context) string {
	h, _ := ctx.Value(ctxSession).(string)
	return h
}

func csrfFromContext(ctx context.Context) string {
	t, _ := ctx.Value(ctxCSRF).(string)
	return t
}

// ---- middleware ------------------------------------------------------------

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if strings.HasPrefix(r.URL.Path, "/static/") || strings.HasPrefix(r.URL.Path, "/media/") || r.URL.Path == "/healthz" {
			return
		}
		s.log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", float64(time.Since(start).Microseconds())/1000,
			"ip", s.clientIP(r),
		)
	})
}

func withRecover(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic", "path", r.URL.Path, "panic", rec)
				http.Error(w, "内部错误", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	const csp = "default-src 'self'; img-src 'self' data: https://image.tmdb.org; " +
		"connect-src 'self' https://api.themoviedb.org https://image.tmdb.org; script-src 'self'; style-src 'self'; " +
		"font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/static/") || r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if !s.limiter.Allow("ip:"+s.clientIP(r), s.now()) {
			w.Header().Set("Retry-After", "5")
			s.renderError(w, r, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			hash := auth.HashToken(c.Value)
			sess, err := s.store.SessionByTokenHash(ctx, hash, s.now())
			if err == nil {
				u, err := s.store.UserByID(ctx, sess.UserID)
				if err == nil {
					ctx = context.WithValue(ctx, ctxUser, &u)
					ctx = context.WithValue(ctx, ctxSession, hash)
				}
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) withCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var token string
		if c, err := r.Cookie(csrfCookie); err == nil {
			token = c.Value
		}
		if token == "" {
			fresh, err := auth.NewToken(32)
			if err != nil {
				s.renderError(w, r, http.StatusInternalServerError, "无法初始化安全令牌")
				return
			}
			token = fresh
			s.setCookie(w, csrfCookie, token, 12*3600)
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			submitted := r.Header.Get("X-CSRF-Token")
			if submitted == "" {
				if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
					r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUpload+(2<<20))
					if err := r.ParseMultipartForm(16 << 20); err != nil {
						http.Error(w, "上传表单无效或超出大小限制", http.StatusBadRequest)
						return
					}
					submitted = r.PostFormValue("csrf")
				} else if err := r.ParseForm(); err == nil {
					submitted = r.PostFormValue("csrf")
				}
			}
			if submitted == "" || subtle.ConstantTimeCompare([]byte(submitted), []byte(token)) != 1 {
				s.renderError(w, r, http.StatusForbidden, "表单已过期，请刷新页面后重试")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxCSRF, token)))
	})
}

// ---- cookies & flash -------------------------------------------------------

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.SecureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) setSession(w http.ResponseWriter, userID int64, ip, ua string) error {
	token, err := auth.NewToken(32)
	if err != nil {
		return err
	}
	expires := s.now().Add(s.cfg.SessionTTL)
	if err := s.store.CreateSession(context.Background(), auth.HashToken(token), userID, ip, ua, expires); err != nil {
		return err
	}
	s.setCookie(w, sessionCookie, token, int(s.cfg.SessionTTL.Seconds()))
	return nil
}

func (s *Server) clearSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = s.store.DeleteSession(context.Background(), auth.HashToken(c.Value))
	}
	s.setCookie(w, sessionCookie, "", -1)
}

func (s *Server) setFlash(w http.ResponseWriter, msg string) {
	s.setCookie(w, flashCookie, base64.RawURLEncoding.EncodeToString([]byte(msg)), 120)
}

func (s *Server) popFlash(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(flashCookie)
	if err != nil || c.Value == "" {
		return ""
	}
	s.setCookie(w, flashCookie, "", -1)
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (s *Server) setInviteFlash(w http.ResponseWriter, code string) {
	s.setCookie(w, inviteCookie, code, 300)
}

func (s *Server) popInviteFlash(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(inviteCookie)
	if err != nil || c.Value == "" {
		return ""
	}
	s.setCookie(w, inviteCookie, "", -1)
	return c.Value
}

// ---- request helpers -------------------------------------------------------

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if ip := net.ParseIP(first); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	u := userFromContext(r.Context())
	if u == nil {
		target := "/login"
		if next := r.URL.RequestURI(); next != "/" {
			target += "?next=" + url.QueryEscape(next)
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return nil, false
	}
	return u, true
}

func (s *Server) requireSpace(w http.ResponseWriter, r *http.Request, u *store.User) (store.Space, bool) {
	sp, err := s.store.SpaceByID(r.Context(), u.SpaceID)
	if err != nil {
		s.log.Error("load space", "space_id", u.SpaceID, "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "共享空间加载失败")
		return store.Space{}, false
	}
	return sp, true
}

func safeNext(next string) string {
	next = strings.TrimSpace(next)
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, "\\") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.IsAbs() || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return next
}

// cleanupMultipart releases temporary upload files.
func cleanupMultipart(r *http.Request) {
	if r.MultipartForm != nil {
		_ = r.MultipartForm.RemoveAll()
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DB().PingContext(r.Context()); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}

// ---- static assets ---------------------------------------------------------

type asset struct {
	data        []byte
	gz          []byte
	contentType string
	etag        string
}

func (s *Server) loadAssets() error {
	assets := make(map[string]asset, 32)
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		ct := mimeForExt(path.Ext(p))
		a := asset{data: data, contentType: ct, etag: `"` + hex.EncodeToString(sum[:6]) + `"`}
		if compressible(ct) && len(data) > 512 {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			if _, err := gz.Write(data); err == nil && gz.Close() == nil {
				a.gz = buf.Bytes()
			}
		}
		assets[p] = a
		return nil
	})
	if err != nil {
		return fmt.Errorf("web: load static assets: %w", err)
	}
	s.assets = assets
	return nil
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	a, ok := s.assets[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", a.contentType)
	w.Header().Set("ETag", a.etag)
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	w.Header().Add("Vary", "Accept-Encoding")
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == a.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(a.gz)
		return
	}
	_, _ = w.Write(a.data)
}

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	if userFromContext(r.Context()) == nil {
		http.NotFound(w, r)
		return
	}
	rel := r.PathValue("dir") + "/" + r.PathValue("file")
	switch path.Ext(rel) {
	case ".webp", ".jpg", ".jpeg", ".png":
	default:
		http.NotFound(w, r)
		return
	}
	abs, err := s.media.Abs(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeForExt(path.Ext(rel)))
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func mimeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func compressible(ct string) bool {
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "javascript") ||
		strings.Contains(ct, "svg") || strings.HasPrefix(ct, "application/json")
}

// ---- status recorder / gzip ------------------------------------------------

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	compress    bool
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	h := g.Header()
	ct := h.Get("Content-Type")
	if h.Get("Content-Encoding") == "" && code == http.StatusOK && compressible(ct) {
		g.compress = true
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length")
		h.Add("Vary", "Accept-Encoding")
		g.gz = gzip.NewWriter(g.ResponseWriter)
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if g.compress {
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipResponseWriter) Close() error {
	if g.gz != nil {
		return g.gz.Close()
	}
	return nil
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}

// ---- misc helpers ----------------------------------------------------------

func parseInt64(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func (s *Server) loadMovie(r *http.Request, spaceID int64, idStr string, includeDeleted bool) (store.Movie, error) {
	id, ok := parseInt64(idStr)
	if !ok {
		return store.Movie{}, store.ErrNotFound
	}
	return s.store.MovieByID(r.Context(), spaceID, id, includeDeleted)
}

func isNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }
