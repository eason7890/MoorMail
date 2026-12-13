package api

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"

	"moormail/internal/mail"
	"moormail/internal/store"
	"moormail/internal/totp"
	"moormail/internal/translate"
)

// ---------- 2FA (TOTP) ----------

func (s *Server) handle2FAStatus(w http.ResponseWriter, r *http.Request) {
	u, err := s.st.GetUserByUsername(userFrom(r).Username)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": u.TOTPEnabled})
}

func (s *Server) handle2FASetup(w http.ResponseWriter, r *http.Request) {
	u, err := s.st.GetUserByUsername(userFrom(r).Username)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	secret := totp.NewSecret()
	writeJSON(w, 200, map[string]any{
		"secret": secret,
		"url":    totp.URL("MoorMail", u.Username, secret),
	})
}

func (s *Server) handle2FAEnable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Secret string `json:"secret"`
		Code   string `json:"code"`
	}
	if err := readJSON(w, r, &req); err != nil || req.Secret == "" {
		writeErr(w, 400, "参数错误")
		return
	}
	u, err := s.st.GetUserByUsername(userFrom(r).Username)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	if !totp.Validate(req.Secret, req.Code) {
		writeErr(w, 400, "动态验证码错误")
		return
	}
	if err := s.st.SetTOTP(u.ID, req.Secret, true); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handle2FADisable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	_ = readJSON(w, r, &req)
	u, err := s.st.GetUserByUsername(userFrom(r).Username)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	if u.TOTPEnabled && !totp.Validate(u.TOTPSecret, req.Code) {
		writeErr(w, 400, "动态验证码错误")
		return
	}
	_ = s.st.ClearTOTP(u.ID)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 导出 .eml / .mbox ----------

func safeEmName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		s = "message"
	}
	repl := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "\n", " ", "\r", " ")
	s = repl.Replace(s)
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80])
	}
	return s
}

func (s *Server) handleEml(w http.ResponseWriter, r *http.Request) {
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
	if m.RawPath == "" {
		writeErr(w, 404, "该邮件没有原始归档")
		return
	}
	rp, perr := s.resolvePath(m.RawPath)
	if perr != nil {
		writeErr(w, 400, "非法归档路径")
		return
	}
	f, err := os.Open(rp)
	if err != nil {
		writeErr(w, 404, "原始文件已丢失")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "message/rfc822")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": safeEmName(m.Subject) + ".eml"}))
	_, _ = io.Copy(w, f)
}

func (s *Server) handleExportMbox(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	refs, err := s.st.MessageRawPaths(id)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	if !s.accountOwned(userFrom(r).UserID, id) {
		denyOwnership(w)
		return
	}
	if len(refs) == 0 {
		writeErr(w, 404, "该账号没有可导出的归档邮件")
		return
	}
	w.Header().Set("Content-Type", "application/mbox")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fmt.Sprintf("account_%d.mbox", id)}))
	for _, ref := range refs {
		rp, perr := s.resolvePath(ref.Path)
		if perr != nil {
			continue
		}
		f, e := os.Open(rp)
		if e != nil {
			continue
		}
		_, _ = io.WriteString(w, "From MAILER-DAEMON Thu Jan  1 00:00:00 1970\n")
		br := bufio.NewReaderSize(f, 1<<20)
		lastNL := true
		for {
			line, lerr := br.ReadBytes('\n')
			if len(line) > 0 {
				if bytes.HasPrefix(line, []byte("From ")) {
					_, _ = io.WriteString(w, ">")
				}
				_, _ = w.Write(line)
				lastNL = line[len(line)-1] == '\n'
			}
			if lerr == io.EOF {
				break
			}
			if lerr != nil {
				break
			}
		}
		if !lastNL {
			_, _ = io.WriteString(w, "\n")
		}
		_, _ = io.WriteString(w, "\n")
		f.Close()
	}
}

// ---------- 维护：附件 GC ----------

func (s *Server) handleGC(w http.ResponseWriter, r *http.Request) {
	removed, freed, err := s.st.CollectAttachmentGarbage(s.cfg.DataDir + "/attach")
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"removed": removed, "freed": freed})
}

// handleImport 导入 .eml / .mbox 到指定账号（或首个文件夹 / 新建「导入」文件夹）。
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	// 使用较低内存阈值解析 multipart（超出部分落临时文件），随后流式读取，避免双倍大内存占用。
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, 400, "表单解析失败（文件过大？）")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	accID, _ := strconv.ParseInt(r.FormValue("accountId"), 10, 64)
	folderID, _ := strconv.ParseInt(r.FormValue("folderId"), 10, 64)
	acc, err := s.st.GetAccount(accID)
	if err != nil {
		writeErr(w, 404, "账号不存在")
		return
	}
	if !s.accountOwned(userFrom(r).UserID, acc.ID) {
		denyOwnership(w)
		return
	}
	if folderID == 0 {
		fs, _ := s.st.ListFolders(accID)
		if len(fs) > 0 {
			folderID = fs[0].ID
		} else {
			id, _ := s.st.UpsertFolder(&store.Folder{AccountID: accID, Name: "导入", Path: "导入"})
			folderID = id
		}
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "缺少文件字段 file")
		return
	}
	defer file.Close()
	count := 0
	_ = mail.StreamMbox(file, func(raw []byte) error {
		uid := s.st.NextLocalUID(folderID)
		if _, e := mail.ImportRaw(s.st, acc, folderID, uid, raw, s.cfg.DataDir+"/eml", s.cfg.DataDir+"/attach"); e == nil {
			count++
		}
		return nil
	})
	s.st.RecomputeUnread(folderID)
	writeJSON(w, 200, map[string]any{"imported": count, "folderId": folderID})
}

// handleTranslate 邮件正文翻译（Gmail 式）。
func (s *Server) handleTranslate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
		Html string `json:"html"`
		To   string `json:"to"`
		From string `json:"from"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if strings.TrimSpace(req.To) == "" {
		req.To = "zh-CN"
	}
	cs := s.currentSettings()
	switch strings.ToLower(strings.TrimSpace(cs.TranslateProvider)) {
	case "", "none", "off", "disabled":
		writeErr(w, 400, "翻译未启用")
		return
	}
	tproxy := strings.TrimSpace(cs.TranslateProxy)
	if tproxy == "" {
		tproxy = cs.Proxy
	}
	if tproxy != "" && !strings.Contains(tproxy, "://") {
		tproxy = "http://" + tproxy
	}
	cfg := translate.Config{
		Provider: cs.TranslateProvider,
		URL:      cs.TranslateURL,
		Key:      cs.TranslateKey,
		Proxy:    tproxy,
	}
	sample := req.Text
	langFamily := func(l string) string {
		if strings.HasPrefix(l, "zh") {
			return "zh"
		}
		if strings.HasPrefix(l, "en") {
			return "en"
		}
		return l
	}
	if strings.TrimSpace(sample) != "" {
		if det := translate.DetectLang(sample); langFamily(det) == langFamily(req.To) {
			writeJSON(w, 200, map[string]any{"sameLang": true, "from": det, "to": req.To, "translated": "", "translatedHtml": ""})
			return
		}
	}
	if strings.TrimSpace(req.Html) != "" {
		outHTML, det, err := translate.TranslateHTML(cfg, req.Html, req.To, req.From)
		if err != nil {
			writeErr(w, 502, "翻译失败: "+err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"translatedHtml": outHTML, "translated": "", "from": det, "to": req.To})
		return
	}
	out, det, err := translate.Translate(cfg, req.Text, req.To, req.From)
	if err != nil {
		writeErr(w, 502, "翻译失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"translated": out, "from": det, "to": req.To})
}
