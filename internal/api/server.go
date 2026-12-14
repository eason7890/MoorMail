package api

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"moormail/internal/config"
	"moormail/internal/mail"
	"moormail/internal/notify"
	"moormail/internal/store"
)

// RuntimeSettings 是可在前端设置中心修改的运行期配置（覆盖 .env 默认值并持久化到 SQLite）。
type RuntimeSettings struct {
	Proxy                string
	TranslateProvider    string
	TranslateURL         string
	TranslateKey         string
	TranslateProxy       string
	AllowPrivateMailHost bool
	SyncInterval         int
	FetchLimit           int
	PageSize             int
	BackupKeep           int
}

const AppVersion = "1.2.2"

//go:embed web/*
var webFS embed.FS

type Server struct {
	cfg      *config.Config
	st       *store.Store
	sessions *sessionStore
	mux      *http.ServeMux

	syncMu  sync.Mutex
	syncing map[int64]bool

	basePath string
	events   *eventHub

	progressMu sync.Mutex
	progress   map[int64]syncProgress

	limiter *loginLimiter

	stop       chan struct{}
	bgWG       sync.WaitGroup
	tokenMu    sync.Mutex
	tokenLocks map[int64]*sync.Mutex

	settings atomic.Value // RuntimeSettings
	notifier *notify.Dispatcher
}

func New(cfg *config.Config, st *store.Store) *Server {
	s := &Server{
		cfg:        cfg,
		st:         st,
		sessions:   newSessionStore(st),
		mux:        http.NewServeMux(),
		syncing:    make(map[int64]bool),
		basePath:   cfg.BasePath,
		events:     newEventHub(),
		progress:   make(map[int64]syncProgress),
		limiter:    newLoginLimiter(),
		stop:       make(chan struct{}),
		tokenLocks: map[int64]*sync.Mutex{},
		notifier:   notify.NewDispatcher(st),
	}
	s.settings.Store(defaultRuntimeSettings(cfg))
	s.loadPersistedSettings()
	s.routes()
	// 后台回填历史附件缺失的 Content-ID（修复企业邮件内联签名/logo 图片不显示）。
	go func() {
		if n, err := mail.BackfillAttachmentCIDs(st, cfg.DataDir, 3000); err == nil && n > 0 {
			log.Printf("已回填 %d 个内联图片 Content-ID", n)
		}
	}()
	return s
}

// defaultRuntimeSettings 用 .env 配置作为初始默认值。
func defaultRuntimeSettings(cfg *config.Config) RuntimeSettings {
	ap := false
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ALLOW_PRIVATE_MAIL_HOST"))) {
	case "1", "true", "yes", "on":
		ap = true
	}
	return RuntimeSettings{
		Proxy:                cfg.Proxy,
		TranslateProvider:    cfg.TranslateProvider,
		TranslateURL:         cfg.TranslateURL,
		TranslateKey:         cfg.TranslateKey,
		TranslateProxy:       cfg.TranslateProxy,
		AllowPrivateMailHost: ap,
		SyncInterval:         cfg.SyncInterval,
		FetchLimit:           cfg.FetchLimit,
		PageSize:             cfg.PageSize,
		BackupKeep:           cfg.BackupKeep,
	}
}

// currentSettings 返回当前运行期配置快照（原子读取，无锁竞争）。
func (s *Server) currentSettings() RuntimeSettings {
	if v, ok := s.settings.Load().(RuntimeSettings); ok {
		return v
	}
	return defaultRuntimeSettings(s.cfg)
}

// applyRuntimeSettings 应用并广播运行期配置（代理立即生效）。
func (s *Server) applyRuntimeSettings(rs RuntimeSettings) {
	s.settings.Store(rs)
	mail.SetDefaultProxy(rs.Proxy)
}

// loadPersistedSettings 从 SQLite 读取前端保存的设置并覆盖 .env 默认值。
func (s *Server) loadPersistedSettings() {
	m, err := s.st.GetSettings()
	if err != nil || len(m) == 0 {
		return
	}
	rs := s.currentSettings()
	if v, ok := m["proxy"]; ok {
		rs.Proxy = v
	}
	if v, ok := m["translate_provider"]; ok {
		rs.TranslateProvider = v
	}
	if v, ok := m["translate_url"]; ok {
		rs.TranslateURL = v
	}
	if v, ok := m["translate_key"]; ok {
		rs.TranslateKey = s.st.Cipher.DecryptOrRaw(v)
	}
	if v, ok := m["translate_proxy"]; ok {
		rs.TranslateProxy = v
	}
	if v, ok := m["allow_private_mail_host"]; ok {
		rs.AllowPrivateMailHost = v == "1" || strings.EqualFold(v, "true")
		mail.SetAllowPrivateMailHost(rs.AllowPrivateMailHost)
	}
	if v, ok := m["sync_interval"]; ok {
		if n, e := strconv.Atoi(v); e == nil {
			rs.SyncInterval = n
		}
	}
	if v, ok := m["fetch_limit"]; ok {
		if n, e := strconv.Atoi(v); e == nil {
			rs.FetchLimit = n
		}
	}
	if v, ok := m["page_size"]; ok {
		if n, e := strconv.Atoi(v); e == nil {
			rs.PageSize = n
		}
	}
	if v, ok := m["backup_keep"]; ok {
		if n, e := strconv.Atoi(v); e == nil {
			rs.BackupKeep = n
		}
	}
	s.applyRuntimeSettings(rs)
}

func (s *Server) Handler() http.Handler {
	// csrf/accessLog 必须紧贴 mux（在剥离 basePath 之后），否则 BASE_PATH 下 /mail/api/* 会被绕过。
	inner := accessLog(csrfProtect(s.mux))
	var h http.Handler = inner
	if s.basePath != "" {
		prefix := s.basePath
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, prefix) {
				http.NotFound(w, r)
				return
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
			if r2.URL.Path == "" {
				r2.URL.Path = "/"
			}
			inner.ServeHTTP(w, r2)
		})
	}
	return securityHeaders(h)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(c int) { r.status = c; r.ResponseWriter.WriteHeader(c) }
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s %d %dms", r.Method, r.URL.Path, rec.status, time.Since(start).Milliseconds())
	})
}

// csrfProtect 对非安全方法的 /api/* 请求做同源校验（Origin/Referer 与 Host 一致）。
func csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		// 强制校验自定义请求头：跨站表单/简单请求无法携带自定义头，借此阻断
		// 空 Origin/Referer 的 CSRF（旧逻辑在二者皆空时直接放行）。
		if !strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Requested-With")), "MoorMail") {
			writeErr(w, http.StatusForbidden, "缺少防跨站请求头")
			return
		}
		sameHost := func(s string) bool {
			if s == "" {
				return true
			}
			u, err := url.Parse(s)
			if err != nil {
				return false
			}
			return strings.EqualFold(u.Host, r.Host)
		}
		origin := r.Header.Get("Origin")
		ref := r.Header.Get("Referer")
		if origin != "" {
			if !sameHost(origin) {
				writeErr(w, http.StatusForbidden, "跨站请求被拒绝")
				return
			}
		} else if ref != "" {
			if !sameHost(ref) {
				writeErr(w, http.StatusForbidden, "跨站请求被拒绝")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https:; style-src 'self' 'unsafe-inline'; script-src 'self'; worker-src 'self'; frame-src 'self' data: blob:; connect-src 'self'; font-src 'self' data:")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	static, _ := fs.Sub(webFS, "web")
	assets := http.StripPrefix("/assets/", http.FileServer(http.FS(static)))
	s.mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile("web/manifest.webmanifest")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/manifest+json")
		_, _ = w.Write(b)
	})
	s.mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile("web/sw.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/javascript")
		scope := s.basePath
		if scope == "" {
			scope = "/"
		}
		if !strings.HasSuffix(scope, "/") {
			scope += "/"
		}
		w.Header().Set("Service-Worker-Allowed", scope)
		_, _ = w.Write(b)
	})
	s.mux.HandleFunc("GET /icon-192.png", func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile("web/icon-192.png")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(b)
	})
	s.mux.Handle("GET /assets/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		assets.ServeHTTP(w, r)
	}))
	s.mux.HandleFunc("GET /", s.index)
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/settings", s.auth(s.handleGetSettings))
	s.mux.HandleFunc("POST /api/settings", s.auth(s.handleSaveSettings))
	s.mux.HandleFunc("GET /api/settings/notify", s.auth(s.handleGetNotify))
	s.mux.HandleFunc("PUT /api/settings/notify", s.auth(s.handleSaveNotify))
	s.mux.HandleFunc("POST /api/settings/notify/test-ai", s.auth(s.handleTestAI))
	s.mux.HandleFunc("POST /api/settings/notify/test-channel", s.auth(s.handleTestChannel))
	s.mux.HandleFunc("POST /api/messages/{id}/ai-analyze", s.auth(s.handleAIAnalyze))
	s.mux.HandleFunc("GET /api/backup", s.auth(s.handleBackup))
	s.mux.HandleFunc("POST /api/backup/restore", s.auth(s.handleRestoreBackup))

	s.mux.HandleFunc("POST /api/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/me", s.auth(s.handleMe))
	s.mux.HandleFunc("GET /api/events", s.auth(s.handleEvents))
	s.mux.HandleFunc("POST /api/change-pass", s.auth(s.handleChangePassword))
	s.mux.HandleFunc("POST /api/change-username", s.auth(s.handleChangeUsername))
	s.mux.HandleFunc("GET /api/2fa/status", s.auth(s.handle2FAStatus))
	s.mux.HandleFunc("POST /api/2fa/setup", s.auth(s.handle2FASetup))
	s.mux.HandleFunc("POST /api/2fa/enable", s.auth(s.handle2FAEnable))
	s.mux.HandleFunc("POST /api/2fa/disable", s.auth(s.handle2FADisable))
	s.mux.HandleFunc("GET /api/messages/{id}/eml", s.auth(s.handleEml))
	s.mux.HandleFunc("GET /api/accounts/{id}/export.mbox", s.auth(s.handleExportMbox))
	s.mux.HandleFunc("POST /api/maintenance/gc", s.auth(s.handleGC))
	s.mux.HandleFunc("POST /api/import", s.auth(s.handleImport))

	s.mux.HandleFunc("GET /api/presets", s.auth(s.handlePresets))
	s.mux.HandleFunc("GET /api/accounts", s.auth(s.handleListAccounts))
	s.mux.HandleFunc("POST /api/accounts/reorder", s.auth(s.handleReorderAccounts))
	s.mux.HandleFunc("POST /api/accounts", s.auth(s.handleCreateAccount))
	s.mux.HandleFunc("POST /api/accounts/test", s.auth(s.handleTestAccount))
	s.mux.HandleFunc("PUT /api/accounts/{id}", s.auth(s.handleUpdateAccount))
	s.mux.HandleFunc("DELETE /api/accounts/{id}", s.auth(s.handleDeleteAccount))
	s.mux.HandleFunc("POST /api/accounts/{id}/sync", s.auth(s.handleSyncAccount))
	s.mux.HandleFunc("GET /api/accounts/{id}/folders", s.auth(s.handleFolders))

	s.mux.HandleFunc("POST /api/messages/batch", s.auth(s.handleBatch))
	s.mux.HandleFunc("GET /api/messages", s.auth(s.handleMessages))
	s.mux.HandleFunc("GET /api/messages/{id}", s.auth(s.handleMessage))
	s.mux.HandleFunc("POST /api/messages/{id}/rsvp", s.auth(s.handleRSVP))
	s.mux.HandleFunc("POST /api/messages/{id}/seen", s.auth(s.handleMarkSeen))
	s.mux.HandleFunc("POST /api/messages/read-all", s.auth(s.handleReadAll))
	s.mux.HandleFunc("GET /api/sync/status", s.auth(s.handleSyncStatus))
	s.mux.HandleFunc("POST /api/send", s.auth(s.handleSend))
	s.mux.HandleFunc("GET /api/attachments/{id}", s.auth(s.handleAttachment))
	s.mux.HandleFunc("GET /api/attachments", s.auth(s.handleListAttachments))
	s.mux.HandleFunc("GET /api/attachments/zip", s.auth(s.handleZipAttachments))

	s.mux.HandleFunc("GET /api/contacts", s.auth(s.handleListContacts))
	s.mux.HandleFunc("POST /api/contacts", s.auth(s.handleCreateContact))
	s.mux.HandleFunc("DELETE /api/contacts/{id}", s.auth(s.handleDeleteContact))
	s.mux.HandleFunc("GET /api/contacts/export.csv", s.auth(s.handleContactsExportCSV))
	s.mux.HandleFunc("POST /api/contacts/import", s.auth(s.handleContactsImport))

	s.mux.HandleFunc("POST /api/accounts/{id}/signature", s.auth(s.handleUpdateSignature))

	s.mux.HandleFunc("GET /api/rules", s.auth(s.handleListRules))
	s.mux.HandleFunc("POST /api/rules", s.auth(s.handleCreateRule))
	s.mux.HandleFunc("DELETE /api/rules/{id}", s.auth(s.handleDeleteRule))

	s.mux.HandleFunc("GET /api/templates", s.auth(s.handleListTemplates))
	s.mux.HandleFunc("POST /api/templates", s.auth(s.handleCreateTemplate))
	s.mux.HandleFunc("DELETE /api/templates/{id}", s.auth(s.handleDeleteTemplate))

	s.mux.HandleFunc("GET /api/drafts", s.auth(s.handleListDrafts))
	s.mux.HandleFunc("POST /api/drafts", s.auth(s.handleCreateDraft))
	s.mux.HandleFunc("POST /api/drafts/{id}/send", s.auth(s.handleSendDraft))
	s.mux.HandleFunc("DELETE /api/drafts/{id}", s.auth(s.handleDeleteDraft))
	s.mux.HandleFunc("PUT /api/drafts/{id}", s.auth(s.handleUpdateDraft))

	s.mux.HandleFunc("POST /api/messages/{id}/meta", s.auth(s.handleSetMessageMeta))
	s.mux.HandleFunc("GET /api/messages/{id}/thread", s.auth(s.handleThread))
	s.mux.HandleFunc("DELETE /api/messages/{id}", s.auth(s.handleDeleteMessage))
	s.mux.HandleFunc("POST /api/messages/{id}/unread", s.auth(s.handleUnread))
	s.mux.HandleFunc("POST /api/translate", s.auth(s.handleTranslate))
	s.mux.HandleFunc("POST /api/messages/{id}/note", s.auth(s.handleSetNote))
	s.mux.HandleFunc("POST /api/messages/{id}/move", s.auth(s.handleMoveMessage))

	s.mux.HandleFunc("POST /api/oauth/devicecode", s.auth(s.handleDeviceCode))
	s.mux.HandleFunc("POST /api/oauth/token", s.auth(s.handleOAuthToken))
}

// BeginShutdown 通知 SSE 长连接主动断开，避免停服时硬等超时。
func (s *Server) BeginShutdown() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	if s.limiter != nil {
		s.limiter.Close()
	}
}

// WaitBackground 等待所有纳管后台任务退出（带超时）。
func (s *Server) WaitBackground(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		log.Printf("后台任务关闭超时（%s），继续退出", timeout)
	}
}

// resolvePath 将相对 DataDir 的存储路径解析为绝对路径，并严格防目录穿越。
// 拒绝空路径、绝对路径，以及解析后仍落在 DataDir 之外的路径。
func (s *Server) resolvePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("空路径")
	}
	if filepath.IsAbs(p) {
		return "", fmt.Errorf("非法绝对路径")
	}
	absData, err := filepath.Abs(s.cfg.DataDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(filepath.Join(absData, p))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absData, absTarget)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("路径越界")
	}
	return absTarget, nil
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	html := string(data)
	// 用 <base> + <meta> 传递子路径，避免内联 <script>（可移除 CSP 的 script-src 'unsafe-inline'）。
	html = strings.Replace(html, "<head>",
		"<head>\n<base href=\""+s.basePath+"/\">\n<meta name=\"moormail-base\" content=\""+s.basePath+"\">", 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}

// ---------- 同步调度 ----------

func (s *Server) syncAccount(acc *store.Account) (*mail.SyncResult, error) {
	s.syncMu.Lock()
	if s.syncing[acc.ID] {
		s.syncMu.Unlock()
		return &mail.SyncResult{}, nil
	}
	s.syncing[acc.ID] = true
	s.syncMu.Unlock()
	s.setProgress(acc.ID, syncProgress{Syncing: true, Folder: "准备同步"})
	defer func() {
		s.syncMu.Lock()
		delete(s.syncing, acc.ID)
		s.syncMu.Unlock()
		s.clearProgress(acc.ID)
	}()

	plainPass := ""
	if acc.AuthType != "oauth2" {
		p, err := s.st.Cipher.Decrypt(acc.PasswordEnc)
		if err != nil {
			return nil, err
		}
		plainPass = p
	} else if err := s.ensureFreshToken(acc); err != nil {
		return nil, err
	}

	opts := mail.SyncOptions{
		FetchLimit: s.currentSettings().FetchLimit,
		AttachDir:  s.cfg.DataDir + "/attach",
		EmlDir:     s.cfg.DataDir + "/eml",
		OnNewMessage: func(a *store.Account, f *store.Folder, m *store.Message) {
			s.notifier.Enqueue(a, f, m)
		},
		Progress: func(folder string, done, total int) {
			s.setProgress(acc.ID, syncProgress{Syncing: true, Folder: folder, Done: done, Total: total})
		},
	}
	var res *mail.SyncResult
	var err error
	if acc.AuthType == "cf_temp" {
		r, e := mail.SyncCFTemp(acc, plainPass, s.st, opts)
		res, err = &r, e
	} else {
		res, err = mail.SyncAccount(acc, plainPass, s.st, opts)
	}
	if err == nil {
		s.events.broadcast(fmt.Sprintf("account %d synced", acc.ID))
	}
	return res, err
}

// StartNotifier 启动异步通知流水线（挂载到 bgWG 支持优雅停机）。
func (s *Server) StartNotifier(ctx context.Context) {
	if s.notifier != nil {
		s.notifier.Start(&s.bgWG, ctx)
	}
}

// StartBackgroundSync 周期性同步所有账号。
func (s *Server) StartBackgroundSync(ctx context.Context) {
	// 运行期可改同步间隔：每轮结束后按当前设置重置定时器。
	intervalOf := func() time.Duration {
		iv := time.Duration(s.currentSettings().SyncInterval) * time.Second
		if iv <= 0 {
			iv = 5 * time.Minute
		}
		return iv
	}
	// 启动后先延迟 10 秒跑一轮
	s.goBackground(func() {
		select {
		case <-time.After(10 * time.Second):
		case <-ctx.Done():
			return
		}
		s.syncAll()
		interval := intervalOf()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				s.syncAll()
				if next := intervalOf(); next != interval {
					interval = next
					t.Reset(interval)
				}
			case <-ctx.Done():
				return
			}
		}
	})
}

// StartIdleWatchers 为所有账号启动 IMAP IDLE 实时收信监听。
func (s *Server) StartIdleWatchers(ctx context.Context) {
	accs, err := s.st.ListAllAccounts()
	if err != nil {
		return
	}
	for i := range accs {
		if accs[i].AuthType == "cf_temp" {
			continue // HTTP API 拉取账号不支持 IMAP IDLE
		}
		accID := accs[i].ID
		s.goBackground(func() {
			stop := mail.StartIdle(accID, s.st, mail.IdleWatcherOptions{
				SyncOpt: mail.SyncOptions{FetchLimit: s.currentSettings().FetchLimit, AttachDir: s.cfg.DataDir + "/attach", EmlDir: s.cfg.DataDir + "/eml",
					OnNewMessage: func(a *store.Account, f *store.Folder, m *store.Message) { s.notifier.Enqueue(a, f, m) }},
				OnNew:        func(n int) { s.events.broadcast(fmt.Sprintf("new_mail %d %d", accID, n)) },
				Logf:         func(f string, a ...any) { log.Printf(f, a...) },
				RefreshToken: func(a *store.Account) error { return s.ensureFreshToken(a) },
			})
			<-ctx.Done()
			stop()
		})
	}
}

func (s *Server) syncAll() {
	accs, err := s.st.ListAllAccounts()
	if err != nil {
		return
	}
	for i := range accs {
		if _, err := s.syncAccount(&accs[i]); err != nil {
			log.Printf("同步账号 %d 失败: %v", accs[i].ID, err)
		}
		s.flushIMAPQueue(accs[i].ID)
	}
	// 一轮同步（含各文件夹 reconcile）结束后统一去重，安全清理跨标签/跨文件夹重复邮件。
	if n, err := s.st.DedupeMessages(); err == nil && n > 0 {
		log.Printf("去重：清理 %d 封重复邮件", n)
	}
	s.st.Checkpoint()
}

// ---------- 草稿 / 定时发送调度 ----------

// StartDraftScheduler 每 5 秒检查一次到期的定时/延迟邮件。
func (s *Server) StartDraftScheduler(ctx context.Context) {
	s.goBackground(func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				s.sendDueDrafts()
			case <-ctx.Done():
				return
			}
		}
	})
}

func (s *Server) sendDueDrafts() {
	ds, err := s.st.DueDrafts(time.Now().Unix())
	if err != nil {
		return
	}
	for i := range ds {
		_ = s.sendDraft(&ds[i])
	}
}

func (s *Server) sendDraft(d *store.Draft) error {
	claimed, err := s.st.ClaimDraft(d.ID)
	if err != nil {
		return err
	}
	if !claimed {
		return nil // 已被其他流程发送/发送中，避免重复
	}
	acc, err := s.st.GetAccount(d.AccountID)
	if err != nil {
		_ = s.st.MarkDraftResult(d.ID, 2, "账号不存在")
		return err
	}
	plainPass := ""
	if acc.AuthType != "oauth2" {
		p, err := s.st.Cipher.Decrypt(acc.PasswordEnc)
		if err != nil {
			_ = s.st.MarkDraftResult(d.ID, 2, "凭据解密失败")
			return err
		}
		plainPass = p
	} else if err := s.ensureFreshToken(acc); err != nil {
		_ = s.st.MarkDraftResult(d.ID, 2, err.Error())
		return err
	}
	htmlBody, embeds, cleanupInline, _ := mail.EmbedDataImages(d.BodyHTML, filepath.Join(s.cfg.DataDir, "tmp"))
	defer cleanupInline()
	msg := mail.OutgoingMessage{
		From:        acc.Email,
		FromName:    acc.Name,
		To:          splitAddrs(d.ToAddrs),
		Cc:          splitAddrs(d.CcAddrs),
		Bcc:         splitAddrs(d.BccAddrs),
		Subject:     d.Subject,
		Text:        d.Body,
		HTML:        htmlBody,
		Attachments: embeds,
	}
	if len(msg.To) == 0 {
		_ = s.st.MarkDraftResult(d.ID, 2, "没有收件人")
		return nil
	}
	if err := mail.SendMail(acc, plainPass, msg); err != nil {
		_ = s.st.MarkDraftResult(d.ID, 2, err.Error())
		safe := strings.ReplaceAll(strings.ReplaceAll(err.Error(), "\r", " "), "\n", " ")
		s.events.broadcast(fmt.Sprintf("draft %d failed: %s", d.ID, safe))
		return err
	}
	_ = s.st.MarkDraftResult(d.ID, 1, "")
	s.collectRecipients(acc, msg)
	s.archiveSent(acc, msg)
	return nil
}

// ---------- SSE 事件推送 ----------

type eventHub struct {
	mu   sync.Mutex
	subs map[chan string]struct{}
}

func newEventHub() *eventHub { return &eventHub{subs: make(map[chan string]struct{})} }

func (h *eventHub) subscribe() chan string {
	c := make(chan string, 4)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c
}
func (h *eventHub) unsubscribe(c chan string) {
	h.mu.Lock()
	if _, ok := h.subs[c]; ok {
		delete(h.subs, c)
		close(c)
	}
	h.mu.Unlock()
}
func (h *eventHub) broadcast(msg string) {
	h.mu.Lock()
	for c := range h.subs {
		select {
		case c <- msg:
		default:
		}
	}
	h.mu.Unlock()
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := s.events.subscribe()
	defer s.events.unsubscribe(ch)
	_, _ = fmt.Fprint(w, "event: hello\ndata: ok\n\n")
	fl.Flush()
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-ch:
			if !ok {
				return
			}
			_, _ = fmt.Fprintf(w, "event: sync\ndata: %s\n\n", msg)
			fl.Flush()
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case <-r.Context().Done():
			return
		case <-s.stop:
			return
		}
	}
}

type syncProgress struct {
	Syncing bool
	Folder  string
	Done    int
	Total   int
}

func (s *Server) setProgress(id int64, p syncProgress) {
	s.progressMu.Lock()
	s.progress[id] = p
	s.progressMu.Unlock()
}
func (s *Server) clearProgress(id int64) {
	s.progressMu.Lock()
	delete(s.progress, id)
	s.progressMu.Unlock()
}
func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	out := []map[string]any{}
	for id, p := range s.progress {
		if p.Syncing {
			out = append(out, map[string]any{"accountId": id, "folder": p.Folder, "done": p.Done, "total": p.Total})
		}
	}
	writeJSON(w, 200, out)
}

// ---------- 每日自动数据库备份 ----------

// StartBackupScheduler 启动后 60 秒做首次备份，此后每 24 小时一次，保留最近 N 份。
func (s *Server) StartBackupScheduler(ctx context.Context) {
	dir := filepath.Join(s.cfg.DataDir, "backups")
	_ = os.MkdirAll(dir, 0o755)
	s.goBackground(func() {
		select {
		case <-time.After(60 * time.Second):
		case <-ctx.Done():
			return
		}
		s.doBackup(dir)
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				s.doBackup(dir)
			case <-ctx.Done():
				return
			}
		}
	})
}

func (s *Server) doBackup(dir string) {
	name := "app-" + time.Now().Format("20060102") + ".db"
	path := filepath.Join(dir, name)
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	if err := s.st.BackupTo(tmp); err != nil {
		log.Printf("自动备份失败: %v", err)
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.Printf("自动备份替换失败: %v", err)
		_ = os.Remove(tmp)
		return
	}
	entries, _ := os.ReadDir(dir)
	type fi struct {
		name string
		mod  time.Time
	}
	var files []fi
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".db") {
			if info, err := e.Info(); err == nil {
				files = append(files, fi{e.Name(), info.ModTime()})
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for i, f := range files {
		if i >= s.currentSettings().BackupKeep {
			_ = os.Remove(filepath.Join(dir, f.name))
		}
	}
	// 顺带做一次 CAS 附件垃圾回收（仅删除无任何引用的孤儿文件，共享附件安全）。
	if removed, freed, err := s.st.CollectAttachmentGarbage(filepath.Join(s.cfg.DataDir, "attach")); err == nil && removed > 0 {
		log.Printf("附件 GC：清理 %d 个孤儿文件，释放 %d 字节", removed, freed)
	}
	s.st.Checkpoint()
	log.Printf("已自动备份 %s（保留最近 %d 份）", name, s.currentSettings().BackupKeep)
}
