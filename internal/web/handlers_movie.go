package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"cinema/internal/media"
	"cinema/internal/store"
)

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	b, ok := s.baseOrFail(w, r, "双人观影", "page-home")
	if !ok {
		return
	}
	b.Space = &sp

	movies, err := s.store.ListMovies(r.Context(), sp.ID, false)
	if err != nil {
		s.log.Error("list movies", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "读取观影记录失败")
		return
	}
	views := make([]movieView, 0, len(movies))
	for _, m := range movies {
		views = append(views, s.movieView(m))
	}
	view := &homeView{baseView: b, Movies: views}

	// The detail panel shows the movie from ?m= or the most recently watched.
	if idStr := r.URL.Query().Get("m"); idStr != "" {
		if id, ok := parseInt64(idStr); ok {
			for i := range views {
				if views[i].ID == id {
					view.Current = &views[i]
					break
				}
			}
		}
	}
	if view.Current == nil && len(views) > 0 {
		view.Current = &views[0]
	}
	if view.Current != nil {
		comments, err := s.store.ListComments(r.Context(), view.Current.ID, false)
		if err != nil {
			s.log.Error("list comments", "err", err)
			s.renderError(w, r, http.StatusInternalServerError, "读取短评失败")
			return
		}
		view.Comments = s.commentViews(comments, u.ID, s.cfg.Location)
	}
	s.render(w, "home", http.StatusOK, view)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	trash := r.URL.Query().Get("trash") == "1"
	b, ok := s.baseOrFail(w, r, "观影历史 · 双人观影", "page-history")
	if !ok {
		return
	}
	b.Space = &sp

	movies, err := s.store.ListMovies(r.Context(), sp.ID, trash)
	if err != nil {
		s.log.Error("list movies", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "读取观影记录失败")
		return
	}
	views := make([]movieView, 0, len(movies))
	for _, m := range movies {
		views = append(views, s.movieView(m))
	}
	s.render(w, "history", http.StatusOK, &historyView{
		baseView: b,
		Groups:   groupByWeek(views, s.cfg.Location),
		Trash:    trash,
	})
}

func (s *Server) handleAddPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	b, ok := s.baseOrFail(w, r, "加一部电影 · 双人观影", "page-add")
	if !ok {
		return
	}
	s.render(w, "add", http.StatusOK, &addView{baseView: b})
}

func (s *Server) handleCreateMovie(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	defer cleanupMultipart(r)

	title, err := validateTitle(r.PostFormValue("title"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	year, err := validateYear(r.PostFormValue("year"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	director, err := validateDirector(r.PostFormValue("director"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	watchedOn, err := validateWatchedOn(r.PostFormValue("watched_on"), s.now(), s.cfg.Location)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	m := store.Movie{
		SpaceID:   sp.ID,
		Title:     title,
		Year:      year,
		Director:  director,
		WatchedOn: watchedOn,
		CreatedBy: u.ID,
	}
	if id, ok := parseInt64(r.PostFormValue("tmdb_id")); ok {
		m.TMDBID = &id
	}

	poster, err := s.receivePoster(w, r, nil)
	if err != nil {
		var uerr userError
		if errors.As(err, &uerr) {
			http.Error(w, uerr.Error(), uerr.status)
			return
		}
		s.log.Error("process poster", "err", err)
		http.Error(w, "海报处理失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	m.Poster400, m.Poster800, m.PosterRemote = poster.Path400, poster.Path800, poster.Remote

	if err := s.store.CreateMovie(r.Context(), &m); err != nil {
		s.media.Remove(poster.Path400, poster.Path800)
		s.log.Error("create movie", "err", err)
		http.Error(w, "保存失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	s.setFlash(w, "已加入观影记录")
	http.Redirect(w, r, "/?m="+strconv.FormatInt(m.ID, 10), http.StatusSeeOther)
}

func (s *Server) handleEditPage(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	m, err := s.loadMovie(r, sp.ID, r.PathValue("id"), false)
	if err != nil {
		if isNotFound(err) {
			s.renderError(w, r, http.StatusNotFound, "这条观影记录不存在或已被删除")
			return
		}
		s.log.Error("load movie", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "读取记录失败")
		return
	}
	b, ok := s.baseOrFail(w, r, "编辑记录 · 双人观影", "page-edit")
	if !ok {
		return
	}
	b.Space = &sp
	mv := s.movieView(m)
	live, err := s.store.ListComments(r.Context(), m.ID, false)
	if err != nil {
		s.log.Error("list comments", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "读取短评失败")
		return
	}
	deleted, err := s.store.ListComments(r.Context(), m.ID, true)
	if err != nil {
		s.log.Error("list deleted comments", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "读取短评失败")
		return
	}
	s.render(w, "edit", http.StatusOK, &editView{
		baseView:        b,
		Movie:           &mv,
		Comments:        s.commentViews(live, u.ID, s.cfg.Location),
		DeletedComments: s.commentViews(deleted, u.ID, s.cfg.Location),
	})
}

func (s *Server) handleUpdateMovie(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	defer cleanupMultipart(r)

	m, err := s.loadMovie(r, sp.ID, r.PathValue("id"), false)
	if err != nil {
		if isNotFound(err) {
			s.renderError(w, r, http.StatusNotFound, "这条观影记录不存在或已被删除")
			return
		}
		s.log.Error("load movie", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "读取记录失败")
		return
	}

	title, err := validateTitle(r.PostFormValue("title"))
	if err == nil {
		var year *int
		year, err = validateYear(r.PostFormValue("year"))
		if err == nil {
			var director string
			director, err = validateDirector(r.PostFormValue("director"))
			if err == nil {
				var watchedOn string
				watchedOn, err = validateWatchedOn(r.PostFormValue("watched_on"), s.now(), s.cfg.Location)
				if err == nil {
					m.Title, m.Year, m.Director, m.WatchedOn = title, year, director, watchedOn
				}
			}
		}
	}
	if err != nil {
		s.renderEditError(w, r, u, sp, m, err.Error())
		return
	}

	poster, err := s.receivePoster(w, r, &m)
	if err != nil {
		var uerr userError
		if errors.As(err, &uerr) {
			s.renderEditError(w, r, u, sp, m, uerr.Error())
			return
		}
		s.log.Error("process poster", "err", err)
		s.renderEditError(w, r, u, sp, m, "海报处理失败，请稍后重试")
		return
	}

	if err := s.store.UpdateMovieMeta(r.Context(), &m); err != nil {
		s.media.Remove(poster.Path400, poster.Path800)
		s.log.Error("update movie", "err", err)
		s.renderEditError(w, r, u, sp, m, "保存失败，请稍后重试")
		return
	}
	if poster.Changed {
		old400, old800 := m.Poster400, m.Poster800
		oldRemote := m.PosterRemote
		if err := s.store.UpdateMoviePoster(r.Context(), sp.ID, m.ID, poster.Path400, poster.Path800, poster.Remote); err != nil {
			s.media.Remove(poster.Path400, poster.Path800)
			s.log.Error("update poster", "err", err)
			s.renderEditError(w, r, u, sp, m, "海报保存失败，请稍后重试")
			return
		}
		if !oldRemote && poster.Changed {
			s.media.Remove(old400, old800)
		}
	}
	s.setFlash(w, "记录已更新")
	http.Redirect(w, r, "/movies/"+strconv.FormatInt(m.ID, 10)+"/edit", http.StatusSeeOther)
}

// renderEditError re-renders the edit form with a message and the unsaved
// values the user typed.
func (s *Server) renderEditError(w http.ResponseWriter, r *http.Request, u *store.User, sp store.Space, m store.Movie, msg string) {
	b, ok := s.baseOrFail(w, r, "编辑记录 · 双人观影", "page-edit")
	if !ok {
		return
	}
	b.Error = msg
	b.Space = &sp
	mv := s.movieView(m)
	live, err := s.store.ListComments(r.Context(), m.ID, false)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取短评失败")
		return
	}
	deleted, err := s.store.ListComments(r.Context(), m.ID, true)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "读取短评失败")
		return
	}
	s.render(w, "edit", http.StatusBadRequest, &editView{
		baseView:        b,
		Movie:           &mv,
		Comments:        s.commentViews(live, u.ID, s.cfg.Location),
		DeletedComments: s.commentViews(deleted, u.ID, s.cfg.Location),
	})
}

func (s *Server) handleDeleteMovie(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	m, err := s.loadMovie(r, sp.ID, r.PathValue("id"), false)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "这条观影记录不存在或已被删除")
		return
	}
	if err := s.store.SetMovieDeleted(r.Context(), sp.ID, m.ID, true); err != nil {
		s.log.Error("delete movie", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "删除失败，请稍后重试")
		return
	}
	s.setFlash(w, "已移入回收站，可随时恢复")
	http.Redirect(w, r, "/history", http.StatusSeeOther)
}

func (s *Server) handleRestoreMovie(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	m, err := s.loadMovie(r, sp.ID, r.PathValue("id"), true)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "这条观影记录不存在")
		return
	}
	if err := s.store.SetMovieDeleted(r.Context(), sp.ID, m.ID, false); err != nil {
		s.log.Error("restore movie", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "恢复失败，请稍后重试")
		return
	}
	s.setFlash(w, "已恢复到观影历史")
	http.Redirect(w, r, "/history", http.StatusSeeOther)
}

// posterInput is the outcome of parsing the poster fields of a form.
type posterInput struct {
	Path400 string
	Path800 string
	Remote  bool
	Changed bool
}

// userError carries a message and status code that are safe to show.
type userError struct {
	msg    string
	status int
}

func (e userError) Error() string { return e.msg }

// receivePoster validates a new poster from either an uploaded file or the
// TMDB URL fallback. It returns Changed=false when the form carried neither.
func (s *Server) receivePoster(w http.ResponseWriter, r *http.Request, existing *store.Movie) (posterInput, error) {
	file, _, err := r.FormFile("poster")
	switch {
	case err == nil:
		defer file.Close()
		res, perr := s.media.Process(file)
		if perr != nil {
			switch {
			case errors.Is(perr, media.ErrTooLarge):
				return posterInput{}, userError{msg: "海报文件过大（上限 " + humanBytes(s.cfg.MaxUpload) + "）", status: http.StatusRequestEntityTooLarge}
			case errors.Is(perr, media.ErrUnsupported):
				return posterInput{}, userError{msg: "海报仅支持 JPEG / PNG / WebP / GIF 图片", status: http.StatusUnsupportedMediaType}
			case errors.Is(perr, media.ErrDimensions):
				return posterInput{}, userError{msg: "海报尺寸不合法（需在 60–8000 像素之间）", status: http.StatusBadRequest}
			default:
				s.log.Error("media process", "err", perr)
				return posterInput{}, userError{msg: "海报处理失败，请换一张图片", status: http.StatusInternalServerError}
			}
		}
		return posterInput{Path400: res.Path400, Path800: res.Path800, Remote: false, Changed: true}, nil
	case !errors.Is(err, http.ErrMissingFile):
		return posterInput{}, userError{msg: "读取上传文件失败", status: http.StatusBadRequest}
	}

	remoteURL, verr := validateTMDBImageURL(r.PostFormValue("poster_remote"))
	if verr != nil {
		return posterInput{}, userError{msg: verr.Error(), status: http.StatusBadRequest}
	}
	if remoteURL == "" {
		return posterInput{}, nil
	}
	if existing != nil && existing.PosterRemote && existing.Poster400 == remoteURL {
		return posterInput{}, nil
	}
	return posterInput{Path400: remoteURL, Path800: remoteURL, Remote: true, Changed: true}, nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n/(1<<10))
	default:
		return strconv.FormatInt(n, 10) + " B"
	}
}

// ---- comments --------------------------------------------------------------

func (s *Server) handleCreateComment(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	m, err := s.loadMovie(r, sp.ID, r.PathValue("id"), false)
	if err != nil {
		if isNotFound(err) {
			s.renderError(w, r, http.StatusNotFound, "这条观影记录不存在或已被删除")
			return
		}
		s.log.Error("load movie", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "读取记录失败")
		return
	}
	body, err := validateCommentBody(r.PostFormValue("body"))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	c := store.Comment{MovieID: m.ID, UserID: u.ID, Body: body}
	if err := s.store.CreateComment(r.Context(), &c); err != nil {
		s.log.Error("create comment", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "发送失败，请稍后重试")
		return
	}
	target := safeNext(r.PostFormValue("next"))
	if target == "/" {
		target = "/#m-" + strconv.FormatInt(m.ID, 10)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// commentTarget resolves a comment plus its movie and verifies both belong to
// the caller's space.
func (s *Server) commentTarget(r *http.Request, spaceID int64, includeDeleted bool) (store.Comment, store.Movie, error) {
	id, ok := parseInt64(r.PathValue("id"))
	if !ok {
		return store.Comment{}, store.Movie{}, store.ErrNotFound
	}
	c, err := s.store.CommentByID(r.Context(), id, includeDeleted)
	if err != nil {
		return store.Comment{}, store.Movie{}, err
	}
	m, err := s.store.MovieByID(r.Context(), spaceID, c.MovieID, true)
	if err != nil {
		return store.Comment{}, store.Movie{}, store.ErrNotFound
	}
	return c, m, nil
}

func (s *Server) handleUpdateComment(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	c, m, err := s.commentTarget(r, sp.ID, false)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "这条短评不存在或已被删除")
		return
	}
	body, err := validateCommentBody(r.PostFormValue("body"))
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateCommentBody(r.Context(), c.ID, body); err != nil {
		s.log.Error("update comment", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "保存失败，请稍后重试")
		return
	}
	s.setFlash(w, "短评已更新")
	target := safeNext(r.PostFormValue("next"))
	if target == "/" {
		target = "/movies/" + strconv.FormatInt(m.ID, 10) + "/edit"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	c, m, err := s.commentTarget(r, sp.ID, false)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "这条短评不存在或已被删除")
		return
	}
	if err := s.store.SetCommentDeleted(r.Context(), c.ID, true); err != nil {
		s.log.Error("delete comment", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "删除失败，请稍后重试")
		return
	}
	s.setFlash(w, "短评已删除，可在编辑页恢复")
	http.Redirect(w, r, "/movies/"+strconv.FormatInt(m.ID, 10)+"/edit", http.StatusSeeOther)
}

func (s *Server) handleRestoreComment(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	c, m, err := s.commentTarget(r, sp.ID, true)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "这条短评不存在")
		return
	}
	if err := s.store.SetCommentDeleted(r.Context(), c.ID, false); err != nil {
		s.log.Error("restore comment", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "恢复失败，请稍后重试")
		return
	}
	s.setFlash(w, "短评已恢复")
	http.Redirect(w, r, "/movies/"+strconv.FormatInt(m.ID, 10)+"/edit", http.StatusSeeOther)
}
