package api

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"moormail/internal/mail"
)

// settingsDTO 是前端设置中心“网络与翻译”读取/保存的配置结构。
type settingsDTO struct {
	Proxy                string `json:"proxy"`
	TranslateProvider    string `json:"translateProvider"`
	TranslateURL         string `json:"translateUrl"`
	TranslateKey         string `json:"translateKey"`
	TranslateProxy       string `json:"translateProxy"`
	AllowPrivateMailHost bool   `json:"allowPrivateMailHost"`
	SyncInterval         int    `json:"syncInterval"`
	FetchLimit           int    `json:"fetchLimit"`
	PageSize             int    `json:"pageSize"`
	BackupKeep           int    `json:"backupKeep"`
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	cs := s.currentSettings()
	writeJSON(w, 200, settingsDTO{
		Proxy:                cs.Proxy,
		TranslateProvider:    cs.TranslateProvider,
		TranslateURL:         cs.TranslateURL,
		TranslateKey:         cs.TranslateKey,
		TranslateProxy:       cs.TranslateProxy,
		AllowPrivateMailHost: cs.AllowPrivateMailHost,
		SyncInterval:         cs.SyncInterval,
		FetchLimit:           cs.FetchLimit,
		PageSize:             cs.PageSize,
		BackupKeep:           cs.BackupKeep,
	})
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsDTO
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	prov := strings.ToLower(strings.TrimSpace(req.TranslateProvider))
	switch prov {
	case "", "none", "off", "disabled", "google", "mymemory", "libre", "deepl", "aa1":
	default:
		writeErr(w, 400, "不支持的翻译引擎: "+req.TranslateProvider)
		return
	}
	req.Proxy = strings.TrimSpace(req.Proxy)
	req.TranslateProxy = strings.TrimSpace(req.TranslateProxy)
	req.TranslateURL = strings.TrimSpace(req.TranslateURL)
	// 代理地址合法性（空/direct/none 放行；其余必须是受支持协议）
	if req.Proxy != "" {
		if _, err := mail.NewDialer(req.Proxy); err != nil {
			writeErr(w, 400, "出站代理地址无效: "+err.Error())
			return
		}
	}
	if req.TranslateProxy != "" {
		if _, err := mail.NewDialer(req.TranslateProxy); err != nil {
			writeErr(w, 400, "翻译代理地址无效: "+err.Error())
			return
		}
	}
	if req.TranslateURL != "" {
		u, err := url.Parse(req.TranslateURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeErr(w, 400, "翻译服务地址必须是合法的 http(s) URL")
			return
		}
	}
	// 数值范围收敛，避免误填导致异常
	if req.SyncInterval < 0 {
		req.SyncInterval = 0
	}
	if req.FetchLimit < 0 {
		req.FetchLimit = 0
	}
	if req.PageSize < 1 {
		req.PageSize = 50
	}
	if req.PageSize > 500 {
		req.PageSize = 500
	}
	if req.BackupKeep < 1 {
		req.BackupKeep = 7
	}

	rs := s.currentSettings()
	rs.Proxy = req.Proxy
	if prov == "" {
		prov = "disabled"
	}
	rs.TranslateProvider = prov
	rs.TranslateURL = req.TranslateURL
	rs.TranslateKey = req.TranslateKey
	rs.TranslateProxy = req.TranslateProxy
	rs.AllowPrivateMailHost = req.AllowPrivateMailHost
	rs.SyncInterval = req.SyncInterval
	rs.FetchLimit = req.FetchLimit
	rs.PageSize = req.PageSize
	rs.BackupKeep = req.BackupKeep

	keyEnc, err := s.st.Cipher.Encrypt(rs.TranslateKey)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	kv := map[string]string{
		"proxy":                   rs.Proxy,
		"translate_provider":      rs.TranslateProvider,
		"translate_url":           rs.TranslateURL,
		"translate_key":           keyEnc,
		"translate_proxy":         rs.TranslateProxy,
		"allow_private_mail_host": boolStr(rs.AllowPrivateMailHost),
		"sync_interval":           strconv.Itoa(rs.SyncInterval),
		"fetch_limit":             strconv.Itoa(rs.FetchLimit),
		"page_size":               strconv.Itoa(rs.PageSize),
		"backup_keep":             strconv.Itoa(rs.BackupKeep),
	}
	if err := s.st.SetSettings(kv); err != nil {
		writeInternalErr(w, err)
		return
	}
	s.applyRuntimeSettings(rs)
	mail.SetAllowPrivateMailHost(rs.AllowPrivateMailHost)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
