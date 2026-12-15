package web

import (
	"errors"
	"net/http"
	"strings"

	"cinema/internal/auth"
	"cinema/internal/store"
)

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if userFromContext(r.Context()) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	b, ok := s.baseOrFail(w, r, "登录 · 双人观影", "page-auth")
	if !ok {
		return
	}
	s.render(w, "login", http.StatusOK, &authView{baseView: b, Mode: "login", Next: safeNext(r.URL.Query().Get("next"))})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.authLimiter.Allow("login:"+ip, s.now()) {
		s.renderError(w, r, http.StatusTooManyRequests, "登录尝试过于频繁，请稍后再试")
		return
	}
	next := safeNext(r.PostFormValue("next"))
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")

	renderFail := func(status int, msg string) {
		b, ok := s.baseOrFail(w, r, "登录 · 双人观影", "page-auth")
		if !ok {
			return
		}
		b.Error = msg
		s.render(w, "login", status, &authView{baseView: b, Mode: "login", Next: next, Username: username})
	}

	if username == "" || password == "" {
		renderFail(http.StatusBadRequest, "请填写用户名和密码")
		return
	}

	u, err := s.store.UserByUsername(r.Context(), username)
	if err != nil {
		// Burn comparable CPU time so unknown users are not distinguishable.
		_, _ = auth.VerifyPassword(s.dummyHash, password)
		s.log.Warn("login failed", "user", username, "ip", ip, "reason", "unknown user")
		renderFail(http.StatusUnauthorized, "用户名或密码不正确")
		return
	}
	okPw, err := auth.VerifyPassword(u.PasswordHash, password)
	if err != nil || !okPw {
		s.log.Warn("login failed", "user", username, "ip", ip, "reason", "bad password")
		renderFail(http.StatusUnauthorized, "用户名或密码不正确")
		return
	}
	if err := s.setSession(w, u.ID, ip, r.UserAgent()); err != nil {
		s.log.Error("create session", "err", err)
		renderFail(http.StatusInternalServerError, "登录失败，请稍后重试")
		return
	}
	s.log.Info("login ok", "user", u.ID, "ip", ip)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleRegisterPage(w http.ResponseWriter, r *http.Request) {
	if userFromContext(r.Context()) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	b, ok := s.baseOrFail(w, r, "注册 · 双人观影", "page-auth")
	if !ok {
		return
	}
	s.render(w, "register", http.StatusOK, &authView{
		baseView: b,
		Mode:     "register",
		Invite:   strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("invite"))),
	})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.authLimiter.Allow("register:"+ip, s.now()) {
		s.renderError(w, r, http.StatusTooManyRequests, "注册请求过于频繁，请稍后再试")
		return
	}
	rawName := strings.TrimSpace(r.PostFormValue("username"))
	displayRaw := r.PostFormValue("display_name")
	password := r.PostFormValue("password")
	rawInvite := r.PostFormValue("invite")

	renderFail := func(status int, msg string) {
		b, ok := s.baseOrFail(w, r, "注册 · 双人观影", "page-auth")
		if !ok {
			return
		}
		b.Error = msg
		s.render(w, "register", status, &authView{
			baseView: b, Mode: "register", Username: rawName,
			Invite: strings.ToUpper(strings.TrimSpace(rawInvite)),
		})
	}

	username, err := validateUsername(rawName)
	if err != nil {
		renderFail(http.StatusBadRequest, err.Error())
		return
	}
	display, err := validateDisplayName(displayRaw, username)
	if err != nil {
		renderFail(http.StatusBadRequest, err.Error())
		return
	}
	if err := validatePassword(password); err != nil {
		renderFail(http.StatusBadRequest, err.Error())
		return
	}
	invite, err := validateInviteCode(rawInvite)
	if err != nil {
		renderFail(http.StatusBadRequest, err.Error())
		return
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		s.log.Error("hash password", "err", err)
		renderFail(http.StatusInternalServerError, "注册失败，请稍后重试")
		return
	}

	user := &store.User{Username: username, DisplayName: display, PasswordHash: hash}
	now := s.now()

	if invite != "" {
		if err := s.store.JoinSpaceWithInvite(r.Context(), user, auth.HashInviteCode(invite), now); err != nil {
			switch {
			case errors.Is(err, store.ErrInviteInvalid):
				renderFail(http.StatusBadRequest, "邀请码无效、已被使用或已过期")
			case errors.Is(err, store.ErrSpaceFull):
				renderFail(http.StatusConflict, "该空间已经有两位成员了")
			case errors.Is(err, store.ErrConflict):
				renderFail(http.StatusConflict, "这个用户名已被占用")
			default:
				s.log.Error("join space", "err", err)
				renderFail(http.StatusInternalServerError, "注册失败，请稍后重试")
			}
			return
		}
		if err := s.setSession(w, user.ID, ip, r.UserAgent()); err != nil {
			s.log.Error("create session", "err", err)
			renderFail(http.StatusInternalServerError, "注册成功但登录失败，请手动登录")
			return
		}
		s.setFlash(w, "已加入共享空间，开始记录吧")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	code, err := auth.NewInviteCode()
	if err != nil {
		s.log.Error("invite code", "err", err)
		renderFail(http.StatusInternalServerError, "注册失败，请稍后重试")
		return
	}
	spaceName := display + " 的放映室"
	if err := s.store.CreateSpaceWithOwner(r.Context(), user, spaceName, auth.HashInviteCode(code), now.Add(s.cfg.InviteTTL)); err != nil {
		if errors.Is(err, store.ErrConflict) {
			renderFail(http.StatusConflict, "这个用户名已被占用")
			return
		}
		s.log.Error("create space", "err", err)
		renderFail(http.StatusInternalServerError, "注册失败，请稍后重试")
		return
	}
	if err := s.setSession(w, user.ID, ip, r.UserAgent()); err != nil {
		s.log.Error("create session", "err", err)
		renderFail(http.StatusInternalServerError, "注册成功但登录失败，请手动登录")
		return
	}
	s.setInviteFlash(w, code)
	http.Redirect(w, r, "/invite", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSession(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handleInvitePage(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	b, ok := s.baseOrFail(w, r, "邀请另一半 · 双人观影", "page-invite")
	if !ok {
		return
	}
	code := s.popInviteFlash(w, r)
	b.Space = &sp
	pending := sp.InviteUsedAt == nil && sp.InviteExpires != nil && sp.InviteExpires.After(s.now())
	b.InvitePending = pending
	if pending {
		b.InviteExpires = sp.InviteExpires.In(s.cfg.Location).Format("2006年1月2日 15:04")
	}
	view := &inviteView{baseView: b, Code: code}
	if code != "" {
		view.CodeExp = b.InviteExpires
	}
	s.render(w, "invite", http.StatusOK, view)
}

func (s *Server) handleGenerateInvite(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sp, ok := s.requireSpace(w, r, u)
	if !ok {
		return
	}
	members, err := s.store.Members(r.Context(), sp.ID)
	if err != nil {
		s.log.Error("count members", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "生成邀请码失败")
		return
	}
	if len(members) >= 2 {
		s.renderError(w, r, http.StatusConflict, "空间已有两位成员，不再需要邀请码")
		return
	}
	code, err := auth.NewInviteCode()
	if err != nil {
		s.log.Error("invite code", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "生成邀请码失败")
		return
	}
	if err := s.store.SetInvite(r.Context(), sp.ID, auth.HashInviteCode(code), s.now().Add(s.cfg.InviteTTL)); err != nil {
		s.log.Error("set invite", "err", err)
		s.renderError(w, r, http.StatusInternalServerError, "生成邀请码失败")
		return
	}
	s.setInviteFlash(w, code)
	http.Redirect(w, r, "/invite?new=1", http.StatusSeeOther)
}
