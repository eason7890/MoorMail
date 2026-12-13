package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"moormail/internal/store"
	"moormail/internal/totp"
)

const sessionCookie = "moormail_session"

type session struct {
	UserID   int64
	Username string
	Exp      time.Time
}

type sessionStore struct {
	st *store.Store
}

func newSessionStore(st *store.Store) *sessionStore {
	st.CleanSessions(time.Now().Unix())
	return &sessionStore{st: st}
}

type limEntry struct {
	count int
	first time.Time
}
type loginLimiter struct {
	mu   sync.Mutex
	m    map[string]*limEntry
	stop chan struct{}
	once sync.Once
}

func newLoginLimiter() *loginLimiter {
	l := &loginLimiter{m: map[string]*limEntry{}, stop: make(chan struct{})}
	go func() {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				l.cleanup()
			case <-l.stop:
				return
			}
		}
	}()
	return l
}

// Close 停止后台清理 goroutine，供优雅退出时释放资源。
func (l *loginLimiter) Close() {
	l.once.Do(func() { close(l.stop) })
}

func (l *loginLimiter) cleanup() {
	now := time.Now()
	l.mu.Lock()
	for k, e := range l.m {
		if now.Sub(e.first) > 10*time.Minute {
			delete(l.m, k)
		}
	}
	l.mu.Unlock()
}

func ipKey(ip string) string     { return "ip:" + ip }
func userKey(user string) string { return "user:" + strings.ToLower(strings.TrimSpace(user)) }

func (l *loginLimiter) blockedOne(key string) bool {
	e := l.m[key]
	if e == nil {
		return false
	}
	if time.Since(e.first) > 10*time.Minute {
		delete(l.m, key)
		return false
	}
	return e.count >= 8
}

// blocked 同时检查 IP 与用户名两个维度，任一超限即视为封禁。
func (l *loginLimiter) blocked(ip, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.blockedOne(ipKey(ip)) {
		return true
	}
	if strings.TrimSpace(user) != "" && l.blockedOne(userKey(user)) {
		return true
	}
	return false
}

func (l *loginLimiter) failOne(key string) {
	e := l.m[key]
	if e == nil || time.Since(e.first) > 10*time.Minute {
		l.m[key] = &limEntry{count: 1, first: time.Now()}
	} else {
		e.count++
	}
}

func (l *loginLimiter) fail(ip, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failOne(ipKey(ip))
	if strings.TrimSpace(user) != "" {
		l.failOne(userKey(user))
	}
}

func (l *loginLimiter) reset(ip, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, ipKey(ip))
	delete(l.m, userKey(user))
}

// isPrivateIP 判断地址是否属于内网/回环/链路本地/未指定等“不可信”范围。
func isPrivateIP(s string) bool {
	ip := net.ParseIP(strings.TrimSpace(s))
	if ip == nil {
		return true // 解析失败按不可信处理
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	return false
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		// 单值 X-Real-IP 优先；否则从 X-Forwarded-For 右侧取第一个非内网地址，
		// 绝不取最左 [0]（可被客户端随意伪造，绕过登录爆破限流）。
		if x := strings.TrimSpace(r.Header.Get("X-Real-IP")); x != "" {
			return x
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				ip := strings.TrimSpace(parts[i])
				if ip == "" {
					continue
				}
				if !isPrivateIP(ip) {
					return ip
				}
			}
			// 全部为内网/受信任代理时，返回最右（最接近本机）的值
			if n := len(parts); n > 0 {
				return strings.TrimSpace(parts[n-1])
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *sessionStore) create(uid int64, name string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	exp := time.Now().Add(30 * 24 * time.Hour)
	_ = s.st.SaveSession(tok, uid, name, exp.Unix())
	return tok
}

func (s *sessionStore) get(tok string) (session, bool) {
	rec, err := s.st.GetSession(tok)
	if err != nil || rec.Exp < time.Now().Unix() {
		return session{}, false
	}
	return session{UserID: rec.UserID, Username: rec.Username, Exp: time.Unix(rec.Exp, 0)}, true
}

func (s *sessionStore) del(tok string) {
	_ = s.st.DeleteSession(tok)
}

type ctxKey string

const userCtxKey ctxKey = "user"

func userFrom(r *http.Request) session {
	if v := r.Context().Value(userCtxKey); v != nil {
		if sess, ok := v.(session); ok {
			return sess
		}
	}
	return session{}
}

func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "未登录")
			return
		}
		sess, ok := s.sessions.get(c.Value)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "登录已过期")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), userCtxKey, sess)))
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeInternalErr(w http.ResponseWriter, err error) {
	log.Printf("内部错误: %v", err)
	writeErr(w, http.StatusInternalServerError, "服务器内部错误")
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	return json.NewDecoder(r.Body).Decode(v)
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, val string, maxAge int) {
	// Secure 仅在本机 TLS 或经可信反代且 X-Forwarded-Proto=https 时启用，
	// 避免 HTTP 部署下 Cookie 因 Secure 被浏览器丢弃。
	secure := r.TLS != nil || (s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
	path := s.basePath
	if path == "" {
		path = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    val,
		Path:     path,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Pass     string `json:"pass"`
		Totp     string `json:"totp"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	ip := s.clientIP(r)
	if s.limiter.blocked(ip, req.Username) {
		writeErr(w, http.StatusTooManyRequests, "登录尝试过于频繁，请 10 分钟后再试")
		return
	}
	u, err := s.st.GetUserByUsername(req.Username)
	if err != nil {
		s.limiter.fail(ip, req.Username)
		writeErr(w, 401, "用户名或密码错误")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Pass)) != nil {
		s.limiter.fail(ip, req.Username)
		writeErr(w, 401, "用户名或密码错误")
		return
	}
	if u.TOTPEnabled {
		if req.Totp == "" {
			writeJSON(w, 200, map[string]any{"need2fa": true})
			return
		}
		if !totp.Validate(u.TOTPSecret, req.Totp) {
			s.limiter.fail(ip, req.Username)
			writeErr(w, 401, "动态验证码错误")
			return
		}
	}
	s.limiter.reset(ip, req.Username)
	tok := s.sessions.create(u.ID, u.Username)
	s.setSessionCookie(w, r, tok, 30*24*3600)
	// 首次使用默认密码登录时提示强制改密。
	mustChange := s.cfg.AdminPassword == "admin" && req.Pass == "admin"
	writeJSON(w, 200, map[string]any{"ok": true, "username": u.Username, "mustChangePass": mustChange})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.del(c.Value)
	}
	s.setSessionCookie(w, r, "", -1)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	sess := userFrom(r)
	writeJSON(w, 200, map[string]any{"username": sess.Username})
}

func (s *Server) handleChangeUsername(w http.ResponseWriter, r *http.Request) {
	sess := userFrom(r)
	var req struct {
		Username string `json:"username"`
		Pass     string `json:"pass"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	name := strings.TrimSpace(req.Username)
	if n := len([]rune(name)); n < 2 || n > 32 {
		writeErr(w, 400, "用户名长度需 2-32 个字符")
		return
	}
	if strings.ContainsAny(name, " \t\r\n/@\\:") {
		writeErr(w, 400, "用户名不能包含空格或 / @ : 等字符")
		return
	}
	u, err := s.st.GetUserByUsername(sess.Username)
	if err != nil {
		writeErr(w, 400, "用户不存在")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Pass)) != nil {
		writeErr(w, 400, "当前密码错误")
		return
	}
	if name != u.Username {
		if err := s.st.UpdateUsername(u.ID, name); err != nil {
			if errors.Is(err, store.ErrUsernameTaken) {
				writeErr(w, 400, "用户名已被占用")
			} else {
				writeInternalErr(w, err)
			}
			return
		}
	}
	// 改用户名后失效历史会话并签发新会话（Cookie 名不变）
	_ = s.st.DeleteUserSessions(u.ID)
	tok := s.sessions.create(u.ID, name)
	s.setSessionCookie(w, r, tok, 30*24*3600)
	writeJSON(w, 200, map[string]any{"ok": true, "username": name})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	sess := userFrom(r)
	var req struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if len(req.New) < 6 {
		writeErr(w, 400, "新密码至少 6 位")
		return
	}
	u, err := s.st.GetUserByUsername(sess.Username)
	if err != nil {
		writeErr(w, 400, "用户不存在")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Old)) != nil {
		writeErr(w, 400, "原密码错误")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.New), bcrypt.DefaultCost)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if err := s.st.UpdateUserPassword(u.ID, string(hash)); err != nil {
		writeInternalErr(w, err)
		return
	}
	// 改密后失效所有历史会话，并签发新会话
	_ = s.st.DeleteUserSessions(u.ID)
	tok := s.sessions.create(u.ID, u.Username)
	s.setSessionCookie(w, r, tok, 30*24*3600)
	writeJSON(w, 200, map[string]any{"ok": true})
}
