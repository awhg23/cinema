package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"cinema/internal/config"
	"cinema/internal/store"
)

// ---- harness ---------------------------------------------------------------

type testApp struct {
	t   *testing.T
	cfg config.Config
	st  *store.Store
	ts  *httptest.Server
}

func testConfig(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	return config.Config{
		Addr:         "127.0.0.1:0",
		BaseURL:      "http://example.test",
		DataDir:      dir,
		DBPath:       filepath.Join(dir, "cinema.db"),
		MediaDir:     filepath.Join(dir, "media"),
		TMDBAPIKey:   config.DefaultTMDBPlaceholder,
		SecureCookie: false,
		TrustProxy:   false,
		SessionTTL:   time.Hour,
		InviteTTL:    time.Hour,
		MaxUpload:    4 << 20,
		PosterFormat: "webp",
		RateBurst:    10000,
		RateEvery:    time.Millisecond,
		AuthBurst:    100,
		AuthEvery:    time.Millisecond,
		Location:     time.UTC,
	}
}

func newTestApp(t *testing.T, mutate func(*config.Config)) *testApp {
	t.Helper()
	cfg := testConfig(t)
	if mutate != nil {
		mutate(&cfg)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	srv, err := New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		st.Close()
	})
	return &testApp{t: t, cfg: cfg, st: st, ts: ts}
}

type testClient struct {
	app  *testApp
	http *http.Client
	jar  *cookiejar.Jar
}

func (a *testApp) client() *testClient {
	jar, err := cookiejar.New(nil)
	if err != nil {
		a.t.Fatalf("cookie jar: %v", err)
	}
	c := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &testClient{app: a, http: c, jar: jar}
}

func (c *testClient) cookie(name string) string {
	u, _ := url.Parse(c.app.ts.URL)
	for _, ck := range c.jar.Cookies(u) {
		if ck.Name == name {
			return ck.Value
		}
	}
	return ""
}

func (c *testClient) do(req *http.Request) (*http.Response, string) {
	c.app.t.Helper()
	req.Header.Set("Accept-Encoding", "identity")
	res, err := c.http.Do(req)
	if err != nil {
		c.app.t.Fatalf("%s %s: %v", req.Method, req.URL.String(), err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		c.app.t.Fatalf("read body: %v", err)
	}
	return res, string(body)
}

func (c *testClient) get(path string) (*http.Response, string) {
	req, err := http.NewRequest(http.MethodGet, c.app.ts.URL+path, nil)
	if err != nil {
		c.app.t.Fatalf("new request: %v", err)
	}
	return c.do(req)
}

func (c *testClient) ensureCSRF() string {
	if c.cookie(csrfCookie) == "" {
		c.get("/login")
	}
	token := c.cookie(csrfCookie)
	if token == "" {
		c.app.t.Fatal("csrf cookie was not set")
	}
	return token
}

func (c *testClient) postForm(path string, form url.Values) (*http.Response, string) {
	c.app.t.Helper()
	if form == nil {
		form = url.Values{}
	}
	form.Set("csrf", c.ensureCSRF())
	req, err := http.NewRequest(http.MethodPost, c.app.ts.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		c.app.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.do(req)
}

func (c *testClient) postMultipart(path string, fields map[string]string, fileField, filename string, data []byte) (*http.Response, string) {
	c.app.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			c.app.t.Fatalf("write field: %v", err)
		}
	}
	if err := mw.WriteField("csrf", c.ensureCSRF()); err != nil {
		c.app.t.Fatalf("write csrf: %v", err)
	}
	if fileField != "" {
		fw, err := mw.CreateFormFile(fileField, filename)
		if err != nil {
			c.app.t.Fatalf("create form file: %v", err)
		}
		if _, err := fw.Write(data); err != nil {
			c.app.t.Fatalf("write file: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		c.app.t.Fatalf("close writer: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, c.app.ts.URL+path, &buf)
	if err != nil {
		c.app.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return c.do(req)
}

func (c *testClient) login(username, password string) *http.Response {
	res, _ := c.postForm("/login", url.Values{
		"username": {username},
		"password": {password},
		"next":     {"/"},
	})
	return res
}

func (c *testClient) register(username, display, password, invite string) (*http.Response, string) {
	return c.postForm("/register", url.Values{
		"username":     {username},
		"display_name": {display},
		"password":     {password},
		"invite":       {invite},
	})
}

func sampleJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func mustMatch(t *testing.T, body, pattern, label string) {
	t.Helper()
	re := regexp.MustCompile(pattern)
	if !re.MatchString(body) {
		t.Fatalf("%s: pattern %q not found in body:\n%s", label, pattern, body)
	}
}

func mustNotMatch(t *testing.T, body, pattern, label string) {
	t.Helper()
	if regexp.MustCompile(pattern).MatchString(body) {
		t.Fatalf("%s: pattern %q unexpectedly found", label, pattern)
	}
}

// ---- end-to-end journey ----------------------------------------------------

func TestTwoPersonJourney(t *testing.T) {
	app := newTestApp(t, nil)
	today := time.Now().In(app.cfg.Location).Format("2006-01-02")

	alice := app.client()
	// 1. anonymous home redirects to login
	res, _ := alice.get("/")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login") {
		t.Fatalf("anonymous home: status=%d location=%q", res.StatusCode, res.Header.Get("Location"))
	}

	// 2. register creator -> invite page with one-time code
	res, _ = alice.get("/login")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login page status=%d", res.StatusCode)
	}
	res, body := alice.register("alice", "小艾", "correct-horse-1", "")
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/invite" {
		t.Fatalf("creator register: status=%d loc=%q body=%s", res.StatusCode, res.Header.Get("Location"), body)
	}
	code := alice.cookie(inviteCookie)
	if len(code) != 9 {
		t.Fatalf("invite flash cookie missing: %q", code)
	}

	res, body = alice.get("/invite")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("invite page status=%d", res.StatusCode)
	}
	if !strings.Contains(body, code) {
		t.Fatalf("invite page does not show the code %q", code)
	}
	mustMatch(t, body, `class="code"[^>]*>`+regexp.QuoteMeta(code), "invite code markup")

	// 3. empty home shows the counter and onboarding
	_, body = alice.get("/")
	mustMatch(t, body, `已经一起看\s*<strong>0</strong>\s*场电影`, "empty counter")
	mustMatch(t, body, "开始你们的双人观影记录", "onboarding")

	// 4. second person joins with the code
	bob := app.client()
	res, body = bob.register("bob", "小博", "correct-horse-2", code)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatalf("join register: status=%d loc=%q body=%s", res.StatusCode, res.Header.Get("Location"), body)
	}
	mustMatch(t, mustHome(t, bob), `已经一起看\s*<strong>0</strong>\s*场电影`, "bob sees counter")

	// 5. the invite is single use: a third account cannot join
	carol := app.client()
	res, body = carol.register("carol", "", "correct-horse-3", code)
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(body, "邀请码无效") {
		t.Fatalf("reused invite: status=%d body=%s", res.StatusCode, body)
	}

	// 6. add a movie with a poster upload
	poster := sampleJPEG(t, 1000, 1500)
	res, body = alice.postMultipart("/movies", map[string]string{
		"title":      "千与千寻",
		"year":       "2001",
		"director":   "宫崎骏",
		"watched_on": today,
		"tmdb_id":    "129",
	}, "poster", "poster.jpg", poster)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/?m=1" {
		t.Fatalf("create movie: status=%d loc=%q body=%s", res.StatusCode, res.Header.Get("Location"), body)
	}

	var p400, p800 string
	var remote int
	if err := app.st.DB().QueryRow(`SELECT poster_400, poster_800, poster_remote FROM movies WHERE id = 1`).
		Scan(&p400, &p800, &remote); err != nil {
		t.Fatalf("load poster columns: %v", err)
	}
	if !strings.HasSuffix(p400, "/400.webp") || !strings.HasSuffix(p800, "/800.webp") || remote != 0 {
		t.Fatalf("unexpected poster storage: %q %q remote=%d", p400, p800, remote)
	}

	// 7. home renders the current movie and the "1" counter
	body = mustHome(t, alice)
	mustMatch(t, body, `已经一起看\s*<strong>1</strong>\s*场电影`, "counter after create")
	if !strings.Contains(body, "千与千寻") || !strings.Contains(body, "宫崎骏") {
		t.Fatalf("home missing movie details")
	}

	// 8. stored poster is served to members only
	res, _ = alice.get("/media/" + p400)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/webp" {
		t.Fatalf("media: status=%d type=%q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	res, _ = app.client().get("/media/" + p400)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("anonymous media access: status=%d", res.StatusCode)
	}

	// 9. short reviews show on the correct side
	res, _ = alice.postForm("/movies/1/comments", url.Values{"body": {"画面太美了"}, "next": {"/"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/#m-1" {
		t.Fatalf("alice comment: status=%d loc=%q", res.StatusCode, res.Header.Get("Location"))
	}
	res, _ = bob.postForm("/movies/1/comments", url.Values{"body": {"我也喜欢 <b>这段</b>"}, "next": {"/"}})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("bob comment: status=%d", res.StatusCode)
	}
	body = mustHome(t, alice)
	mustMatch(t, body, `class="msg mine"[\s\S]*?画面太美了`, "alice own bubble")
	mustMatch(t, body, `class="msg theirs"[\s\S]*?我也喜欢`, "partner bubble on the left")
	mustNotMatch(t, body, `<b>这段</b>`, "comment html must be escaped")
	mustMatch(t, body, `&lt;b&gt;这段&lt;/b&gt;`, "escaped comment text")

	// 10. edit title and watch date
	res, body = alice.postMultipart("/movies/1", map[string]string{
		"title":      "千与千寻（重温）",
		"year":       "2001",
		"director":   "宫崎骏",
		"watched_on": today,
	}, "", "", nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/movies/1/edit" {
		t.Fatalf("update movie: status=%d loc=%q body=%s", res.StatusCode, res.Header.Get("Location"), body)
	}
	res, body = alice.get("/movies/1/edit")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "千与千寻（重温）") {
		t.Fatalf("edit page missing updated title (status=%d)", res.StatusCode)
	}

	// 11. history is grouped by ISO week
	_, body = alice.get("/history")
	mustMatch(t, body, `\d{4} 年第 \d+ 周`, "week group label")
	if !strings.Contains(body, "千与千寻（重温）") {
		t.Fatal("history missing movie row")
	}

	// 12. soft delete + restore
	res, _ = alice.postForm("/movies/1/delete", nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/history" {
		t.Fatalf("delete movie: status=%d loc=%q", res.StatusCode, res.Header.Get("Location"))
	}
	body = mustHome(t, alice)
	mustMatch(t, body, `已经一起看\s*<strong>0</strong>\s*场电影`, "counter after delete")
	_, body = alice.get("/history?trash=1")
	if !strings.Contains(body, "千与千寻（重温）") || !strings.Contains(body, "恢复") {
		t.Fatalf("trash page missing deleted movie")
	}
	res, _ = alice.postForm("/movies/1/restore", nil)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("restore movie: status=%d", res.StatusCode)
	}
	body = mustHome(t, alice)
	mustMatch(t, body, `已经一起看\s*<strong>1</strong>\s*场电影`, "counter after restore")

	// 13. comment edit / soft delete / restore
	res, _ = alice.postForm("/comments/1", url.Values{
		"body": {"画面真的太美了"},
		"next": {"/movies/1/edit"},
	})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit comment: status=%d", res.StatusCode)
	}
	res, _ = alice.postForm("/comments/1/delete", nil)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete comment: status=%d", res.StatusCode)
	}
	_, body = alice.get("/movies/1/edit")
	mustMatch(t, body, "已删除的短评", "deleted comment section")
	res, _ = alice.postForm("/comments/1/restore", nil)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("restore comment: status=%d", res.StatusCode)
	}

	// 14. CSRF is enforced
	form := url.Values{"body": {"no token"}}
	req, _ := http.NewRequest(http.MethodPost, app.ts.URL+"/movies/1/comments", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, _ = alice.do(req)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("missing csrf: status=%d, want 403", res.StatusCode)
	}

	// 15. logout invalidates the session
	res, _ = alice.postForm("/logout", nil)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout: status=%d", res.StatusCode)
	}
	res, _ = alice.get("/")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login") {
		t.Fatalf("after logout home: status=%d loc=%q", res.StatusCode, res.Header.Get("Location"))
	}
}

func mustHome(t *testing.T, c *testClient) string {
	t.Helper()
	res, body := c.get("/")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("home status=%d body=%s", res.StatusCode, body)
	}
	return body
}

// ---- invite expiry ---------------------------------------------------------

func TestInviteExpires(t *testing.T) {
	app := newTestApp(t, nil)
	alice := app.client()
	if res, body := alice.register("alice", "艾", "correct-horse-1", ""); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("register: %d %s", res.StatusCode, body)
	}
	code := alice.cookie(inviteCookie)

	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	if _, err := app.st.DB().Exec(`UPDATE spaces SET invite_expires_at = ?`, past); err != nil {
		t.Fatalf("expire invite: %v", err)
	}

	bob := app.client()
	res, body := bob.register("bob", "博", "correct-horse-2", code)
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(body, "邀请码无效") {
		t.Fatalf("expired invite accepted: status=%d body=%s", res.StatusCode, body)
	}
}

// ---- rate limiting ---------------------------------------------------------

func TestLoginRateLimited(t *testing.T) {
	app := newTestApp(t, func(c *config.Config) {
		c.AuthBurst = 2
		c.AuthEvery = time.Hour
	})
	c := app.client()
	form := url.Values{"username": {"nobody"}, "password": {"wrong-password"}, "next": {"/"}}
	for i := 0; i < 2; i++ {
		res, _ := c.postForm("/login", form)
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status=%d", i+1, res.StatusCode)
		}
	}
	res, _ := c.postForm("/login", form)
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third attempt: status=%d, want 429", res.StatusCode)
	}
}

// ---- security headers, gzip, assets ---------------------------------------

func TestSecurityHeadersAndStaticAssets(t *testing.T) {
	app := newTestApp(t, nil)
	c := app.client()
	res, _ := c.get("/login")
	if got := res.Header.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Fatalf("missing CSP: %q", got)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}

	res, body := c.get("/static/app.css")
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("css asset: status=%d type=%q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if len(body) == 0 {
		t.Fatal("empty css")
	}

	// gzip path
	req, _ := http.NewRequest(http.MethodGet, app.ts.URL+"/static/app.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	gzRes, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("gzip request: %v", err)
	}
	gzRes.Body.Close()
	if gzRes.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("app.js not gzipped: %q", gzRes.Header.Get("Content-Encoding"))
	}

	// front-end budget: JS <= 60KB gzipped
	raw, err := staticFS.ReadFile("static/app.js")
	if err != nil {
		t.Fatalf("read app.js: %v", err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		t.Fatalf("gzip app.js: %v", err)
	}
	gz.Close()
	if buf.Len() > 60*1024 {
		t.Fatalf("app.js gzip size %d exceeds 60KB budget", buf.Len())
	}
	t.Logf("app.js raw=%d gzip=%d", len(raw), buf.Len())
}

// ---- week grouping & helpers ----------------------------------------------

func TestGroupByWeek(t *testing.T) {
	loc := time.UTC
	movies := []movieView{
		{ID: 3, WatchedOn: "2026-12-14"},
		{ID: 2, WatchedOn: "2026-12-10"},
		{ID: 1, WatchedOn: "2026-12-01"},
	}
	groups := groupByWeek(movies, loc)
	if len(groups) != 3 {
		t.Fatalf("expected 3 week groups, got %d (%+v)", len(groups), groups)
	}
	if groups[0].Range != "12.14 – 12.20" {
		t.Fatalf("unexpected range: %s", groups[0].Range)
	}
	if groups[1].Range != "12.07 – 12.13" {
		t.Fatalf("unexpected range: %s", groups[1].Range)
	}
	if groups[2].Range != "11.30 – 12.06" {
		t.Fatalf("unexpected range: %s", groups[2].Range)
	}
	if groups[0].Movies[0].ID != 3 {
		t.Fatalf("ordering broken: %+v", groups[0].Movies)
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"":                    "/",
		"/history":            "/history",
		"//evil.com":          "/",
		"https://evil.com":    "/",
		"/movies/1/edit":      "/movies/1/edit",
		"javascript:alert(1)": "/",
		"\\evil":              "/",
		"/redirect?x=1#frag":  "/redirect?x=1#frag",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Fatalf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidation(t *testing.T) {
	if _, err := validateUsername("ab"); err != nil {
		t.Fatalf("valid username rejected: %v", err)
	}
	for _, bad := range []string{"a", "with space", strings.Repeat("x", 25), "bad!", ""} {
		if _, err := validateUsername(bad); err == nil {
			t.Fatalf("username %q should be rejected", bad)
		}
	}
	if err := validatePassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := validateWatchedOn("2030-01-01", time.Now(), time.UTC); err == nil {
		t.Fatal("future watch date accepted")
	}
	if _, err := validateWatchedOn("2026-13-01", time.Now(), time.UTC); err == nil {
		t.Fatal("invalid month accepted")
	}
	if _, err := validateTMDBImageURL("http://image.tmdb.org/t/p/w500/a.jpg"); err == nil {
		t.Fatal("http poster url accepted")
	}
	if _, err := validateTMDBImageURL("https://evil.example/t/p/w500/a.jpg"); err == nil {
		t.Fatal("foreign host accepted")
	}
	if _, err := validateTMDBImageURL("https://image.tmdb.org/x.svg"); err == nil {
		t.Fatal("svg poster url accepted")
	}
	if _, err := validateTMDBImageURL("https://image.tmdb.org/t/p/w500/a.jpg"); err != nil {
		t.Fatalf("valid tmdb url rejected: %v", err)
	}
}

// TestRemotePosterFallback covers the CORS degradation path: the browser sends
// a TMDB URL and the server stores it without downloading anything.
func TestRemotePosterFallback(t *testing.T) {
	app := newTestApp(t, nil)
	c := app.client()
	if res, _ := c.register("solo", "独", "correct-horse-1", ""); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("register: %d", res.StatusCode)
	}
	res, body := c.postMultipart("/movies", map[string]string{
		"title":         "寄生虫",
		"year":          "2019",
		"director":      "奉俊昊",
		"watched_on":    time.Now().Format("2006-01-02"),
		"poster_remote": "https://image.tmdb.org/t/p/w500/abc123.jpg",
	}, "", "", nil)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("create with remote poster: %d %s", res.StatusCode, body)
	}
	var p400 string
	var remote int
	if err := app.st.DB().QueryRow(`SELECT poster_400, poster_remote FROM movies WHERE id = 1`).Scan(&p400, &remote); err != nil {
		t.Fatalf("query poster: %v", err)
	}
	if remote != 1 || p400 != "https://image.tmdb.org/t/p/w500/abc123.jpg" {
		t.Fatalf("unexpected remote poster: %q remote=%d", p400, remote)
	}
	body = mustHome(t, c)
	if !strings.Contains(body, "https://image.tmdb.org/t/p/w500/abc123.jpg") {
		t.Fatal("home does not reference the remote poster")
	}

	// Reject a non-TMDB host.
	res, _ = c.postMultipart("/movies", map[string]string{
		"title":         "恶意",
		"watched_on":    time.Now().Format("2006-01-02"),
		"poster_remote": "https://evil.example/t/p/w500/a.jpg",
	}, "", "", nil)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("foreign poster host: status=%d, want 400", res.StatusCode)
	}
}

// TestUnsupportedUpload ensures the type check refuses non-images.
func TestUnsupportedUpload(t *testing.T) {
	app := newTestApp(t, nil)
	c := app.client()
	if res, _ := c.register("solo", "独", "correct-horse-1", ""); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("register: %d", res.StatusCode)
	}
	res, _ := c.postMultipart("/movies", map[string]string{
		"title":      "假海报",
		"watched_on": time.Now().Format("2006-01-02"),
	}, "poster", "evil.svg", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>"))
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("svg upload: status=%d, want 415", res.StatusCode)
	}
}

// TestHealthz is the readiness probe used by systemd/nginx.
func TestHealthz(t *testing.T) {
	app := newTestApp(t, nil)
	res, body := app.client().get("/healthz")
	if res.StatusCode != http.StatusOK || strings.TrimSpace(body) != "ok" {
		t.Fatalf("healthz: %d %q", res.StatusCode, body)
	}
}

var _ = fmt.Sprintf
var _ = json.Marshal
