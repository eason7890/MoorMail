package api

import (
	"archive/zip"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"moormail/internal/mail"
	"moormail/internal/store"
)

// ---------- presets ----------

func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, mail.Presets)
}

// ---------- accounts ----------

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	sess := userFrom(r)
	accs, err := s.st.ListAccounts(sess.UserID)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if accs == nil {
		accs = []store.Account{}
	}
	writeJSON(w, 200, accs)
}

type createAccountReq struct {
	AccountID    int64  `json:"accountId"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	Provider     string `json:"provider"`
	IMAPHost     string `json:"imapHost"`
	IMAPPort     int    `json:"imapPort"`
	IMAPSSL      bool   `json:"imapSSL"`
	SMTPHost     string `json:"smtpHost"`
	SMTPPort     int    `json:"smtpPort"`
	SMTPSSL      bool   `json:"smtpSSL"`
	Username     string `json:"username"`
	Pass         string `json:"pass"`
	AuthType     string `json:"authType"`
	Color        string `json:"color"`
	Proxy        string `json:"proxy"`
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    int    `json:"expiresIn"`
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	sess := userFrom(r)
	var req createAccountReq
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if req.Email == "" {
		writeErr(w, 400, "邮箱地址必填")
		return
	}
	isCFTemp := req.Provider == "cftemp" || req.AuthType == "cf_temp"
	if isCFTemp {
		req.AuthType = "cf_temp"
		req.Provider = "cftemp"
		req.SMTPHost = ""
		req.SMTPPort = 0
		req.SMTPSSL = false
		if req.IMAPHost == "" {
			writeErr(w, 400, "请填写 Cloudflare Temp Email API 地址")
			return
		}
		if req.Pass == "" {
			writeErr(w, 400, "请填写邮箱地址凭证")
			return
		}
	} else {
		preset := mail.MatchPreset(req.Email)
		if req.IMAPHost == "" {
			req.IMAPHost = preset.IMAPHost
			req.IMAPSSL = preset.IMAPSSL
		}
		if req.IMAPPort == 0 {
			req.IMAPPort = preset.IMAPPort
		}
		if req.SMTPHost == "" {
			req.SMTPHost = preset.SMTPHost
			req.SMTPSSL = preset.SMTPSSL
		}
		if req.SMTPPort == 0 {
			req.SMTPPort = preset.SMTPPort
		}
		if req.Provider == "cf" && req.Email != "" {
			ih, sh := mail.CFHosts(req.Email)
			if req.IMAPHost == "" {
				req.IMAPHost = ih
				req.IMAPSSL = true
				if req.IMAPPort == 0 {
					req.IMAPPort = 993
				}
			}
			if req.SMTPHost == "" {
				req.SMTPHost = sh
				req.SMTPSSL = true
				if req.SMTPPort == 0 {
					req.SMTPPort = 465
				}
			}
		}
		if req.IMAPHost == "" || req.SMTPHost == "" {
			writeErr(w, 400, "请填写 IMAP/SMTP 服务器地址")
			return
		}
	}
	if req.Username == "" {
		req.Username = req.Email
	}
	if req.AuthType == "" {
		req.AuthType = "basic"
	}
	if req.Name == "" {
		req.Name = req.Email
	}
	acc := &store.Account{
		UserID:   sess.UserID,
		Name:     req.Name,
		Email:    req.Email,
		Provider: req.Provider,
		IMAPHost: req.IMAPHost,
		IMAPPort: req.IMAPPort,
		IMAPSSL:  req.IMAPSSL,
		SMTPHost: req.SMTPHost,
		SMTPPort: req.SMTPPort,
		SMTPSSL:  req.SMTPSSL,
		Username: req.Username,
		AuthType: req.AuthType,
		Color:    req.Color,
		Proxy:    req.Proxy,
	}
	id, err := s.st.CreateAccount(acc, req.Pass)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if req.AuthType == "oauth2" && req.AccessToken != "" {
		exp := time.Now().Add(time.Duration(req.ExpiresIn) * time.Second).Unix()
		_ = s.st.UpdateAccountTokens(id, req.AccessToken, req.RefreshToken, exp)
	}
	acc.ID = id
	// 后台触发一次同步（重新读取，确保拿到已加密的密码/令牌等完整字段）
	go func() {
		fresh, e := s.st.GetAccount(id)
		if e != nil {
			return
		}
		_ = s.ensureFreshToken(fresh)
		if _, err := s.syncAccount(fresh); err != nil {
			log.Printf("账号 %d 首次同步失败: %v", fresh.ID, err)
		}
	}()
	writeJSON(w, 200, acc)
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, id) {
		denyOwnership(w)
		return
	}
	if err := s.st.DeleteAccount(id); err != nil {
		writeInternalErr(w, err)
		return
	}
	_ = os.RemoveAll(s.cfg.DataDir + "/eml/" + strconv.FormatInt(id, 10))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleReorderAccounts 保存账号在左侧/设置中的自定义排序（ids 为从前往后的账号 id）。
func (s *Server) handleReorderAccounts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := readJSON(w, r, &req); err != nil || len(req.IDs) == 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	sess := userFrom(r)
	for _, id := range req.IDs {
		if !s.accountOwned(sess.UserID, id) {
			denyOwnership(w)
			return
		}
	}
	if err := s.st.UpdateAccountSortOrder(req.IDs); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSyncAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	acc, err := s.st.GetAccount(id)
	if err != nil {
		writeErr(w, 404, "账号不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, acc.ID) {
		denyOwnership(w)
		return
	}
	res, err := s.syncAccount(acc)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleFolders(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, id) {
		denyOwnership(w)
		return
	}
	folders, err := s.st.ListFolders(id)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if folders == nil {
		folders = []store.Folder{}
	}
	writeJSON(w, 200, folders)
}

// ---------- messages ----------

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	account, _ := strconv.ParseInt(q.Get("account"), 10, 64)
	folder, _ := strconv.ParseInt(q.Get("folder"), 10, 64)
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	adv := parseSearchSyntax(strings.TrimSpace(q.Get("q")))
	pageSize := s.currentSettings().PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	filter := store.MessageFilter{
		AccountID:     account,
		FolderID:      folder,
		OwnerUserID:   userFrom(r).UserID,
		Search:        adv.Search,
		Contact:       strings.TrimSpace(q.Get("contact")),
		Scope:         strings.TrimSpace(q.Get("scope")),
		Limit:         pageSize,
		Offset:        (page - 1) * pageSize,
		FromSearch:    adv.From,
		HasAttachOnly: adv.HasAttach,
		UnreadOnly:    adv.Unread,
		StarredOnly:   adv.Starred,
	}
	msgs, total, err := s.st.ListMessages(filter)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	writeJSON(w, 200, map[string]any{"messages": msgs, "total": total, "page": page, "pageSize": pageSize})
}

func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	m, err := s.st.GetMessage(id)
	if err != nil {
		writeErr(w, 404, "邮件不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, m.AccountID) {
		denyOwnership(w)
		return
	}
	if !m.Seen {
		_ = s.st.MarkSeen(id)
		m.Seen = true
		s.st.RecomputeUnread(m.FolderID)
		s.enqueueRemote(id, "seen", "")
	}
	writeJSON(w, 200, &messageResp{Message: m, CalendarEvent: s.calendarForMessage(m)})
}

func (s *Server) handleMarkSeen(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	m, err := s.st.GetMessage(id)
	if err != nil {
		writeErr(w, 404, "邮件不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, m.AccountID) {
		denyOwnership(w)
		return
	}
	_ = s.st.MarkSeen(id)
	s.st.RecomputeUnread(m.FolderID)
	s.enqueueRemote(id, "seen", "")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	a, owned := s.attachmentOwned(userFrom(r).UserID, id)
	if !owned {
		denyOwnership(w)
		return
	}
	apath, perr := s.resolvePath(a.Path)
	if perr != nil {
		writeErr(w, 400, "非法附件路径")
		return
	}
	f, err := os.Open(apath)
	if err != nil {
		writeErr(w, 404, "附件文件已丢失")
		return
	}
	defer f.Close()
	filename := a.Filename
	if filename == "" {
		filename = "attachment"
	}
	inline := r.URL.Query().Get("inline") == "1" || r.URL.Query().Get("preview") == "1"
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	ct := a.ContentType
	if ct == "" || strings.ContainsAny(ct, "\r\n") {
		ct = "application/octet-stream"
	} else if _, _, e := mime.ParseMediaType(ct); e != nil {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filename}))
	if inline {
		// 内联预览：用 CSP sandbox 隔离，防止 HTML 附件执行脚本（XSS）。
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	_, _ = io.Copy(w, f)
}

// ---------- send ----------

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, 400, "表单解析失败")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	accID, _ := strconv.ParseInt(r.FormValue("accountId"), 10, 64)
	acc, err := s.st.GetAccount(accID)
	if err != nil {
		writeErr(w, 404, "账号不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, acc.ID) {
		denyOwnership(w)
		return
	}

	var tmpFiles []string
	var attachments []mail.OutgoingAttachment
	defer func() {
		for _, f := range tmpFiles {
			_ = os.Remove(f)
		}
	}()
	if r.MultipartForm != nil && r.MultipartForm.File != nil {
		for _, fhs := range r.MultipartForm.File {
			for _, fh := range fhs {
				src, err := fh.Open()
				if err != nil {
					continue
				}
				dir := filepath.Join(s.cfg.DataDir, "tmp")
				_ = os.MkdirAll(dir, 0o755)
				dispName := mail.SanitizeFilename(fh.Filename)
				dst := filepath.Join(dir, fmt.Sprintf("send_%d_%s", time.Now().UnixNano(), dispName))
				out, err := os.Create(dst)
				if err == nil {
					_, _ = io.Copy(out, src)
					out.Close()
					tmpFiles = append(tmpFiles, dst)
					attachments = append(attachments, mail.OutgoingAttachment{Path: dst, Filename: dispName})
				}
				src.Close()
			}
		}
	}

	htmlBody := r.FormValue("html")
	htmlBody, inlineEmbeds, cleanupInline, _ := mail.EmbedDataImages(htmlBody, filepath.Join(s.cfg.DataDir, "tmp"))
	defer cleanupInline()
	attachments = append(attachments, inlineEmbeds...)
	// 转发保留原邮件附件
	if fmid := r.FormValue("forwardFromMessageId"); fmid != "" {
		if fid, e := strconv.ParseInt(fmid, 10, 64); e == nil {
			for _, idstr := range strings.Split(r.FormValue("keepAttachmentIds"), ",") {
				aid, _ := strconv.ParseInt(strings.TrimSpace(idstr), 10, 64)
				if aid <= 0 {
					continue
				}
				if a, err := s.st.GetAttachment(aid); err == nil && a.MessageID == fid {
					if apath, e := s.resolvePath(a.Path); e == nil {
						attachments = append(attachments, mail.OutgoingAttachment{Path: apath, Filename: a.Filename, ContentType: a.ContentType})
					}
				}
			}
		}
	}
	msg := mail.OutgoingMessage{
		From:        acc.Email,
		FromName:    acc.Name,
		To:          splitAddrs(r.FormValue("to")),
		Cc:          splitAddrs(r.FormValue("cc")),
		Bcc:         splitAddrs(r.FormValue("bcc")),
		Subject:     r.FormValue("subject"),
		Text:        r.FormValue("text"),
		HTML:        htmlBody,
		ReadReceipt: r.FormValue("readReceipt") == "1" || r.FormValue("readReceipt") == "on" || r.FormValue("readReceipt") == "true",
		Priority:    r.FormValue("priority"),
		InReplyTo:   r.FormValue("inReplyTo"),
		References:  r.FormValue("references"),
		Attachments: attachments,
	}
	if len(msg.To) == 0 {
		writeErr(w, 400, "至少需要一个收件人")
		return
	}

	plainPass := ""
	if acc.AuthType != "oauth2" {
		p, err := s.st.Cipher.Decrypt(acc.PasswordEnc)
		if err != nil {
			writeErr(w, 500, "账号凭据解密失败")
			return
		}
		plainPass = p
	} else if err := s.ensureFreshToken(acc); err != nil {
		writeInternalErr(w, err)
		return
	}

	if err := mail.SendMail(acc, plainPass, msg); err != nil {
		writeInternalErr(w, err)
		return
	}
	s.archiveSent(acc, msg)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func splitAddrs(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---------- contacts ----------

func (s *Server) handleListContacts(w http.ResponseWriter, r *http.Request) {
	cs, err := s.st.ListContacts()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if cs == nil {
		cs = []store.Contact{}
	}
	writeJSON(w, 200, cs)
}

func (s *Server) handleCreateContact(w http.ResponseWriter, r *http.Request) {
	var c store.Contact
	if err := readJSON(w, r, &c); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	c.Source = "manual"
	id, err := s.st.CreateContact(&c)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	c.ID = id
	writeJSON(w, 200, c)
}

func (s *Server) handleDeleteContact(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	_ = s.st.DeleteContact(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- oauth ----------

func (s *Server) handleDeviceCode(w http.ResponseWriter, r *http.Request) {
	dc, err := mail.StartDeviceCode(s.cfg.MSClientID, s.cfg.MSTenant)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, dc)
}

func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceCode string `json:"deviceCode"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	access, refresh, expiry, pending, err := mail.PollDeviceCode(s.cfg.MSClientID, s.cfg.MSTenant, req.DeviceCode)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if pending {
		writeJSON(w, 200, map[string]any{"pending": true})
		return
	}
	writeJSON(w, 200, map[string]any{
		"accessToken":  access,
		"refreshToken": refresh,
		"expiresIn":    int(expiry - time.Now().Unix()),
	})
}

// ensureFreshToken 确保 OAuth 账号的访问令牌有效。
func (s *Server) ensureFreshToken(acc *store.Account) error {
	if acc.AuthType != "oauth2" {
		return nil
	}
	if acc.RefreshToken == "" {
		return nil
	}
	// 账号级互斥：避免并发刷新导致 Refresh Token 失效（微软会轮换刷新令牌）。
	s.tokenMu.Lock()
	mu := s.tokenLocks[acc.ID]
	if mu == nil {
		mu = &sync.Mutex{}
		s.tokenLocks[acc.ID] = mu
	}
	s.tokenMu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	// 重新加载最新令牌状态（可能在等锁期间已被其它协程刷新）。
	if fresh, err := s.st.GetAccount(acc.ID); err == nil {
		acc.AccessToken = fresh.AccessToken
		acc.RefreshToken = fresh.RefreshToken
		acc.TokenExpiry = fresh.TokenExpiry
	}
	if acc.TokenExpiry > time.Now().Unix()+120 {
		return nil
	}
	access, refresh, exp, err := mail.RefreshAccessToken(s.cfg.MSClientID, s.cfg.MSTenant, acc.RefreshToken)
	if err != nil {
		return err
	}
	acc.AccessToken = access
	acc.RefreshToken = refresh
	acc.TokenExpiry = exp
	return s.st.UpdateAccountTokens(acc.ID, access, refresh, exp)
}

// ---------- Foxmail 套件：签名 / 规则 / 模板 / 草稿 / 标签 ----------

func (s *Server) handleUpdateSignature(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	var req struct {
		Signature     string `json:"signature"`
		SignatureHTML string `json:"signatureHtml"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, id) {
		denyOwnership(w)
		return
	}
	if err := s.st.UpdateAccountSignatureFull(id, req.Signature, req.SignatureHTML); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.st.ListRules()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if rules == nil {
		rules = []store.Rule{}
	}
	writeJSON(w, 200, rules)
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	var rule store.Rule
	if err := readJSON(w, r, &rule); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if rule.Field == "" {
		rule.Field = "subject"
	}
	if rule.Op == "" {
		rule.Op = "contains"
	}
	if rule.Action == "" {
		rule.Action = "label"
	}
	rule.Enabled = true
	id, err := s.st.CreateRule(&rule)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	rule.ID = id
	writeJSON(w, 200, rule)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	_ = s.st.DeleteRule(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	ts, err := s.st.ListTemplates()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if ts == nil {
		ts = []store.Template{}
	}
	writeJSON(w, 200, ts)
}

func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	var t store.Template
	if err := readJSON(w, r, &t); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if t.Name == "" {
		t.Name = "未命名模板"
	}
	id, err := s.st.CreateTemplate(&t)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	t.ID = id
	writeJSON(w, 200, t)
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	_ = s.st.DeleteTemplate(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleListDrafts(w http.ResponseWriter, r *http.Request) {
	ds, err := s.st.ListDrafts()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	uid := userFrom(r).UserID
	owned := make([]store.Draft, 0, len(ds))
	for _, d := range ds {
		if s.accountOwned(uid, d.AccountID) {
			owned = append(owned, d)
		}
	}
	ds = owned
	if ds == nil {
		ds = []store.Draft{}
	}
	writeJSON(w, 200, ds)
}

func (s *Server) handleCreateDraft(w http.ResponseWriter, r *http.Request) {
	var d store.Draft
	if err := readJSON(w, r, &d); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, d.AccountID) {
		denyOwnership(w)
		return
	}
	id, err := s.st.CreateDraft(&d)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	d.ID = id
	writeJSON(w, 200, d)
}

func (s *Server) handleSendDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	d, err := s.st.GetDraft(id)
	if err != nil {
		writeErr(w, 404, "草稿不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, d.AccountID) {
		denyOwnership(w)
		return
	}
	if err := s.sendDraft(d); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	if d, ok := s.draftOwned(userFrom(r).UserID, id); !ok || d == nil {
		denyOwnership(w)
		return
	}
	_ = s.st.DeleteDraft(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSetMessageMeta(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	var req struct {
		Labels  *string `json:"labels"`
		Starred *bool   `json:"starred"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if !s.accountOwnedMsg(userFrom(r).UserID, id) {
		denyOwnership(w)
		return
	}
	if req.Labels != nil {
		_ = s.st.SetMessageLabels(id, *req.Labels)
	}
	if req.Starred != nil {
		_ = s.st.SetMessageStar(id, *req.Starred)
		op := "unstar"
		if *req.Starred {
			op = "star"
		}
		s.enqueueRemote(id, op, "")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- P1：会话 / 备注 / 附件中心 ----------

func (s *Server) handleThread(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	m, err := s.st.GetMessage(id)
	if err != nil {
		writeErr(w, 404, "邮件不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, m.AccountID) {
		denyOwnership(w)
		return
	}
	if m.ThreadID == 0 {
		writeJSON(w, 200, []store.Message{})
		return
	}
	msgs, err := s.st.GetThreadMessages(m.ThreadID)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, msgs)
}

func (s *Server) handleSetNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if m, ok := s.msgOwned(userFrom(r).UserID, id); !ok {
		_ = m
		denyOwnership(w)
		return
	}
	if err := s.st.SetNote(id, req.Note); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	account, _ := strconv.ParseInt(q.Get("account"), 10, 64)
	list, err := s.st.ListAttachments(account, strings.TrimSpace(q.Get("type")), strings.TrimSpace(q.Get("q")), 300, userFrom(r).UserID)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if list == nil {
		list = []store.AttachmentListItem{}
	}
	writeJSON(w, 200, list)
}

func (s *Server) handleZipAttachments(w http.ResponseWriter, r *http.Request) {
	idsStr := r.URL.Query().Get("ids")
	var ids []int64
	for _, p := range strings.Split(idsStr, ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			ids = append(ids, n)
		}
	}
	atts, err := s.st.AttachmentsByIDs(ids)
	if err != nil || len(atts) == 0 {
		writeErr(w, 404, "没有可打包的附件")
		return
	}
	// 仅允许打包当前用户所属账号的附件（防 IDOR）。
	uid := userFrom(r).UserID
	var owned []store.Attachment
	for _, a := range atts {
		if m, e := s.st.GetMessage(a.MessageID); e == nil && s.accountOwned(uid, m.AccountID) {
			owned = append(owned, a)
		}
	}
	if len(owned) == 0 {
		writeErr(w, 404, "没有可打包的附件")
		return
	}
	atts = owned
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "attachments.zip"}))
	zw := zip.NewWriter(w)
	defer zw.Close()
	for _, a := range atts {
		apath, perr := s.resolvePath(a.Path)
		if perr != nil {
			continue
		}
		f, err := os.Open(apath)
		if err != nil {
			continue
		}
		name := mail.SanitizeFilename(a.Filename)
		fw, err := zw.Create(fmt.Sprintf("%d_%s", a.ID, name))
		if err == nil {
			_, _ = io.Copy(fw, f)
		}
		f.Close()
	}
}

func (s *Server) handleMoveMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	var req struct {
		FolderID int64 `json:"folderId"`
	}
	if err := readJSON(w, r, &req); err != nil || req.FolderID == 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	m, err := s.st.GetMessage(id)
	if err != nil {
		writeErr(w, 404, "邮件不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, m.AccountID) {
		denyOwnership(w)
		return
	}
	srcPath, _ := s.st.FolderPathByID(m.FolderID)
	dstFolder, err := s.st.GetFolder(req.FolderID)
	if err != nil {
		writeErr(w, 404, "目标文件夹不存在")
		return
	}
	if err := s.st.MoveMessage(id, req.FolderID); err != nil {
		writeInternalErr(w, err)
		return
	}
	s.enqueueRemoteBefore(m.AccountID, srcPath, m.UID, "move", dstFolder.Path)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// fillAccountFromReq 把创建/测试/更新请求填充到一个 Account（空字段用预设补齐）。
func fillAccountFromReq(acc *store.Account, req createAccountReq) {
	if req.Provider == "cftemp" || req.AuthType == "cf_temp" {
		if req.Username == "" {
			req.Username = req.Email
		}
		if req.Name == "" {
			req.Name = req.Email
		}
		acc.Name = req.Name
		acc.Email = req.Email
		acc.Provider = "cftemp"
		acc.IMAPHost = req.IMAPHost
		acc.IMAPPort = 0
		acc.IMAPSSL = false
		acc.SMTPHost = ""
		acc.SMTPPort = 0
		acc.SMTPSSL = false
		acc.Username = req.Username
		acc.AuthType = "cf_temp"
		acc.Color = req.Color
		acc.Proxy = req.Proxy
		return
	}
	preset := mail.MatchPreset(req.Email)
	if req.IMAPHost == "" {
		req.IMAPHost = preset.IMAPHost
		req.IMAPSSL = preset.IMAPSSL
	}
	if req.IMAPPort == 0 {
		req.IMAPPort = preset.IMAPPort
	}
	if req.SMTPHost == "" {
		req.SMTPHost = preset.SMTPHost
		req.SMTPSSL = preset.SMTPSSL
	}
	if req.SMTPPort == 0 {
		req.SMTPPort = preset.SMTPPort
	}
	if req.Username == "" {
		req.Username = req.Email
	}
	if req.AuthType == "" {
		req.AuthType = "basic"
	}
	if req.Name == "" {
		req.Name = req.Email
	}
	if req.Provider == "cf" && req.Email != "" {
		ih, sh := mail.CFHosts(req.Email)
		if req.IMAPHost == "" {
			req.IMAPHost = ih
			req.IMAPSSL = true
			if req.IMAPPort == 0 {
				req.IMAPPort = 993
			}
		}
		if req.SMTPHost == "" {
			req.SMTPHost = sh
			req.SMTPSSL = true
			if req.SMTPPort == 0 {
				req.SMTPPort = 465
			}
		}
	}
	acc.Name = req.Name
	acc.Email = req.Email
	acc.Provider = req.Provider
	acc.IMAPHost = req.IMAPHost
	acc.IMAPPort = req.IMAPPort
	acc.IMAPSSL = req.IMAPSSL
	acc.SMTPHost = req.SMTPHost
	acc.SMTPPort = req.SMTPPort
	acc.SMTPSSL = req.SMTPSSL
	acc.Username = req.Username
	acc.AuthType = req.AuthType
	acc.Color = req.Color
	acc.Proxy = req.Proxy
}

// handleTestAccount 连接测试：新号用表单项，老号可带 accountId 复用已存凭据。
func (s *Server) handleTestAccount(w http.ResponseWriter, r *http.Request) {
	sess := userFrom(r)
	var req createAccountReq
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	var acc *store.Account
	pass := req.Pass
	if req.AccountID > 0 {
		existing, err := s.st.GetAccount(req.AccountID)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "账号不存在"})
			return
		}
		if !s.accountOwned(sess.UserID, existing.ID) {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "账号不存在"})
			return
		}
		acc = &store.Account{ID: existing.ID, UserID: existing.UserID, Signature: existing.Signature, SignatureHTML: existing.SignatureHTML}
		fillAccountFromReq(acc, req)
		if acc.AuthType == "oauth2" {
			acc.AccessToken = existing.AccessToken
			acc.RefreshToken = existing.RefreshToken
			acc.TokenExpiry = existing.TokenExpiry
			if req.AccessToken != "" {
				acc.AccessToken = req.AccessToken
			}
			if err := s.ensureFreshToken(acc); err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "error": "OAuth 令牌无效: " + err.Error()})
				return
			}
		} else if req.Pass == "" {
			if p, err := s.st.Cipher.Decrypt(existing.PasswordEnc); err == nil {
				pass = p
			}
		}
	} else {
		acc = &store.Account{UserID: sess.UserID}
		fillAccountFromReq(acc, req)
		if acc.AuthType == "oauth2" {
			acc.AccessToken = req.AccessToken
		}
	}
	if acc.AuthType == "cf_temp" {
		if acc.IMAPHost == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "缺少 API 地址"})
			return
		}
		if err := mail.TestCFTempAPI(acc, pass); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	if acc.IMAPHost == "" {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "缺少 IMAP 服务器地址"})
		return
	}
	if err := mail.TestIMAPLogin(acc, pass); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleUpdateAccount 编辑已有账号。
func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	existing, err := s.st.GetAccount(id)
	if err != nil {
		writeErr(w, 404, "账号不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, existing.ID) {
		denyOwnership(w)
		return
	}
	var req createAccountReq
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	acc := &store.Account{ID: existing.ID, UserID: existing.UserID, Signature: existing.Signature, SignatureHTML: existing.SignatureHTML}
	fillAccountFromReq(acc, req)
	if acc.AuthType == "cf_temp" {
		if acc.Email == "" || acc.IMAPHost == "" {
			writeErr(w, 400, "邮箱地址 / API 地址不能为空")
			return
		}
	} else if acc.Email == "" || acc.IMAPHost == "" || acc.SMTPHost == "" {
		writeErr(w, 400, "邮箱地址 / IMAP / SMTP 不能为空")
		return
	}
	if err := s.st.UpdateAccount(acc, req.Pass); err != nil {
		writeInternalErr(w, err)
		return
	}
	if acc.AuthType == "oauth2" && req.AccessToken != "" {
		exp := time.Now().Add(time.Duration(req.ExpiresIn) * time.Second).Unix()
		_ = s.st.UpdateAccountTokens(id, req.AccessToken, req.RefreshToken, exp)
	}
	// 后台同步一次
	acc.ID = id
	go func() {
		if fresh, e := s.st.GetAccount(id); e == nil {
			if _, err := s.syncAccount(fresh); err != nil {
				log.Printf("账号 %d 更新后同步失败: %v", id, err)
			}
		}
	}()
	writeJSON(w, 200, acc)
}

func (s *Server) handleReadAll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Account int64  `json:"account"`
		Folder  int64  `json:"folder"`
		Scope   string `json:"scope"`
		Query   string `json:"q"`
		Contact string `json:"contact"`
	}
	_ = readJSON(w, r, &req)
	if req.Account > 0 && !s.accountOwned(userFrom(r).UserID, req.Account) {
		denyOwnership(w)
		return
	}
	n, err := s.st.MarkAllSeen(store.MessageFilter{
		AccountID: req.Account, FolderID: req.Folder, OwnerUserID: userFrom(r).UserID, Scope: req.Scope, Search: strings.TrimSpace(req.Query), Contact: req.Contact,
	})
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "updated": n})
}

// ---------- 邮件操作 / 健康 / 备份 ----------

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	m, err := s.st.GetMessage(id)
	if err != nil {
		writeErr(w, 404, "邮件不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, m.AccountID) {
		denyOwnership(w)
		return
	}
	srcPath, _ := s.st.FolderPathByID(m.FolderID)
	trashPath := s.st.TrashFolderPath(m.AccountID)
	if err := s.st.TrashMessage(id); err != nil {
		writeInternalErr(w, err)
		return
	}
	if trashPath != "" && trashPath != srcPath {
		s.enqueueRemoteBefore(m.AccountID, srcPath, m.UID, "move", trashPath)
	} else {
		s.enqueueRemoteBefore(m.AccountID, srcPath, m.UID, "delete", "")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleUnread(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	if !s.accountOwnedMsg(userFrom(r).UserID, id) {
		denyOwnership(w)
		return
	}
	if err := s.st.SetUnread(id); err != nil {
		writeInternalErr(w, err)
		return
	}
	s.enqueueRemote(id, "unseen", "")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	db := "ok"
	if err := s.st.Ping(); err != nil {
		db = err.Error()
	}
	status := "ok"
	if db != "ok" {
		status = "degraded"
	}
	writeJSON(w, 200, map[string]any{"status": status, "db": db, "version": AppVersion})
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	dir, err := os.MkdirTemp("", "moormail-backup-*") // 0700，仅当前用户可访问
	if err != nil {
		writeErr(w, 500, "备份失败")
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "backup.db")
	if err := s.st.BackupTo(path); err != nil {
		writeErr(w, 500, "备份失败")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "moormail-backup.db"}))
	http.ServeFile(w, r, path)
}

func (s *Server) handleUpdateDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	var d store.Draft
	if err := readJSON(w, r, &d); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	d.ID = id
	if _, ok := s.draftOwned(userFrom(r).UserID, id); !ok {
		denyOwnership(w)
		return
	}
	if err := s.st.UpdateDraft(id, &d); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "id": id})
}

// handleRestoreBackup 接收上传的 .db 备份，校验后写入待恢复文件并自重启应用（恢复前自动备份当前库）。
func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeErr(w, 400, "上传解析失败（文件过大？）")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "缺少备份文件字段 file")
		return
	}
	defer f.Close()
	dir := filepath.Join(s.cfg.DataDir, "backups")
	_ = os.MkdirAll(dir, 0o755)
	tmp := filepath.Join(dir, fmt.Sprintf("restore-upload-%d.db", time.Now().UnixNano()))
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		writeErr(w, 500, "保存上传失败")
		return
	}
	if _, err := io.Copy(out, io.LimitReader(f, 2<<30)); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		writeErr(w, 500, "写入上传失败")
		return
	}
	out.Close()
	if err := store.ValidateBackupFile(tmp); err != nil {
		_ = os.Remove(tmp)
		writeErr(w, 400, err.Error())
		return
	}
	pending := filepath.Join(s.cfg.DataDir, ".restore-pending.db")
	_ = os.Remove(pending)
	if err := os.Rename(tmp, pending); err != nil {
		_ = os.Remove(tmp)
		writeErr(w, 500, "准备恢复失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "备份已接收，服务即将重启完成恢复"})
	go func() {
		time.Sleep(600 * time.Millisecond)
		// 重启前先走优雅关闭：停后台任务、断 SSE，避免数据库句柄/连接被硬切。
		s.BeginShutdown()
		s.WaitBackground(5 * time.Second)
		_ = s.st.Close()
		if exe, e := os.Executable(); e == nil {
			_ = syscall.Exec(exe, os.Args, os.Environ())
		}
	}()
}
