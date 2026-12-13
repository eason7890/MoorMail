package store

import (
	"strconv"
	"strings"
	"time"
)

// NotifyConfig AI 邮件分析 + 企微/Telegram 通知配置。
type NotifyConfig struct {
	// AI
	AIEnabled      bool   `json:"aiEnabled"`
	AIBaseURL      string `json:"aiBaseUrl"`
	AIAPIKey       string `json:"aiApiKey"`
	AIModel        string `json:"aiModel"`
	AITimeoutSec   int    `json:"aiTimeoutSec"`
	AIMaxChars     int    `json:"aiMaxChars"`
	AIStripQuotes  bool   `json:"aiStripQuotes"`
	AICustomPrompt string `json:"aiCustomPrompt"`
	AIUseProxy     bool   `json:"aiUseProxy"`
	// 分类通知策略
	NormalMode string `json:"normalMode"`
	OTPMode    string `json:"otpMode"`
	PromoMode  string `json:"promoMode"`
	// 过滤与免打扰
	NotifyEnabled  bool    `json:"notifyEnabled"`
	AccountIDs     []int64 `json:"accountIds"`
	QuietEnabled   bool    `json:"quietEnabled"`
	QuietStart     string  `json:"quietStart"`
	QuietEnd       string  `json:"quietEnd"`
	OTPBypassQuiet bool    `json:"otpBypassQuiet"`
	// 企业微信
	WeComEnabled bool   `json:"wecomEnabled"`
	WeComMode    string `json:"wecomMode"`
	WeComWebhook string `json:"wecomWebhook"`
	WeComCorpID  string `json:"wecomCorpId"`
	WeComAgentID string `json:"wecomAgentId"`
	WeComSecret  string `json:"wecomSecret"`
	WeComToUser  string `json:"wecomToUser"`
	// Telegram
	TGEnabled  bool   `json:"tgEnabled"`
	TGBotToken string `json:"tgBotToken"`
	TGChatID   string `json:"tgChatId"`
	TGAPIBase  string `json:"tgApiBase"`
	TGUseProxy bool   `json:"tgUseProxy"`
}

func defaultNotifyConfig() NotifyConfig {
	return NotifyConfig{
		AITimeoutSec:   20,
		AIMaxChars:     12000,
		NormalMode:     "summary",
		OTPMode:        "code_only",
		PromoMode:      "none",
		QuietStart:     "23:00",
		QuietEnd:       "07:00",
		OTPBypassQuiet: true,
		WeComMode:      "webhook",
		WeComToUser:    "@all",
		TGAPIBase:      "https://api.telegram.org",
		TGUseProxy:     true,
	}
}

// MaskSecret 保留前 4 后 4 位，中间以 **** 掩码；过短则整体掩码。
func MaskSecret(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 8 {
		return "********"
	}
	return string(r[:4]) + "****" + string(r[len(r)-4:])
}

// migrateNotify 建 kv_settings 表，并为 messages 增加 notified 列（幂等）。
func (s *Store) migrateNotify() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS kv_settings (
  key TEXT PRIMARY KEY,
  val TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL DEFAULT 0
)`); err != nil {
		return err
	}
	return s.ensureColumn("messages", "notified", "INTEGER DEFAULT 0")
}

func (s *Store) kvGet(key string) (string, bool) {
	var v string
	if err := s.db.QueryRow(`SELECT val FROM kv_settings WHERE key=?`, key).Scan(&v); err != nil {
		return "", false
	}
	return v, true
}

func (s *Store) kvSetMany(kv map[string]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for k, v := range kv {
		if _, e := tx.Exec(`INSERT INTO kv_settings(key,val,updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET val=excluded.val, updated_at=excluded.updated_at`, k, v, now); e != nil {
			_ = tx.Rollback()
			return e
		}
	}
	return tx.Commit()
}

func bstr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
func pbool(v string) bool { return v == "1" || strings.EqualFold(v, "true") }

// GetNotifyConfig 读取并解密通知配置；缺失字段使用默认值。
func (s *Store) GetNotifyConfig() (NotifyConfig, error) {
	cfg := defaultNotifyConfig()
	get := func(k string) (string, bool) { return s.kvGet("notify." + k) }
	if v, ok := get("ai_enabled"); ok {
		cfg.AIEnabled = pbool(v)
	}
	if v, ok := get("ai_base_url"); ok {
		cfg.AIBaseURL = v
	}
	if v, ok := get("ai_api_key"); ok {
		cfg.AIAPIKey = s.Cipher.DecryptOrRaw(v)
	}
	if v, ok := get("ai_model"); ok {
		cfg.AIModel = v
	}
	if v, ok := get("ai_timeout_sec"); ok {
		if n, e := strconv.Atoi(v); e == nil {
			cfg.AITimeoutSec = n
		}
	}
	if v, ok := get("ai_max_chars"); ok {
		if n, e := strconv.Atoi(v); e == nil {
			cfg.AIMaxChars = n
		}
	}
	if v, ok := get("ai_strip_quotes"); ok {
		cfg.AIStripQuotes = pbool(v)
	}
	if v, ok := get("ai_custom_prompt"); ok {
		cfg.AICustomPrompt = v
	}
	if v, ok := get("ai_use_proxy"); ok {
		cfg.AIUseProxy = pbool(v)
	}
	if v, ok := get("normal_mode"); ok {
		cfg.NormalMode = v
	}
	if v, ok := get("otp_mode"); ok {
		cfg.OTPMode = v
	}
	if v, ok := get("promo_mode"); ok {
		cfg.PromoMode = v
	}
	if v, ok := get("notify_enabled"); ok {
		cfg.NotifyEnabled = pbool(v)
	}
	if v, ok := get("account_ids"); ok && strings.TrimSpace(v) != "" {
		for _, p := range strings.Split(v, ",") {
			if n, e := strconv.ParseInt(strings.TrimSpace(p), 10, 64); e == nil && n > 0 {
				cfg.AccountIDs = append(cfg.AccountIDs, n)
			}
		}
	}
	if v, ok := get("quiet_enabled"); ok {
		cfg.QuietEnabled = pbool(v)
	}
	if v, ok := get("quiet_start"); ok && v != "" {
		cfg.QuietStart = v
	}
	if v, ok := get("quiet_end"); ok && v != "" {
		cfg.QuietEnd = v
	}
	if v, ok := get("otp_bypass_quiet"); ok {
		cfg.OTPBypassQuiet = pbool(v)
	}
	if v, ok := get("wecom_enabled"); ok {
		cfg.WeComEnabled = pbool(v)
	}
	if v, ok := get("wecom_mode"); ok && v != "" {
		cfg.WeComMode = v
	}
	if v, ok := get("wecom_webhook"); ok {
		cfg.WeComWebhook = s.Cipher.DecryptOrRaw(v)
	}
	if v, ok := get("wecom_corp_id"); ok {
		cfg.WeComCorpID = v
	}
	if v, ok := get("wecom_agent_id"); ok {
		cfg.WeComAgentID = v
	}
	if v, ok := get("wecom_secret"); ok {
		cfg.WeComSecret = s.Cipher.DecryptOrRaw(v)
	}
	if v, ok := get("wecom_to_user"); ok && v != "" {
		cfg.WeComToUser = v
	}
	if v, ok := get("tg_enabled"); ok {
		cfg.TGEnabled = pbool(v)
	}
	if v, ok := get("tg_bot_token"); ok {
		cfg.TGBotToken = s.Cipher.DecryptOrRaw(v)
	}
	if v, ok := get("tg_chat_id"); ok {
		cfg.TGChatID = v
	}
	if v, ok := get("tg_api_base"); ok && v != "" {
		cfg.TGAPIBase = v
	}
	if v, ok := get("tg_use_proxy"); ok {
		cfg.TGUseProxy = pbool(v)
	}
	return cfg, nil
}

// GetNotifyConfigMasked 返回脱敏配置（敏感字段掩码），供 GET 接口使用。
func (s *Store) GetNotifyConfigMasked() (NotifyConfig, error) {
	cfg, err := s.GetNotifyConfig()
	if err != nil {
		return cfg, err
	}
	cfg.AIAPIKey = MaskSecret(cfg.AIAPIKey)
	cfg.WeComWebhook = MaskSecret(cfg.WeComWebhook)
	cfg.WeComSecret = MaskSecret(cfg.WeComSecret)
	cfg.TGBotToken = MaskSecret(cfg.TGBotToken)
	return cfg, nil
}

// SaveNotifyConfig 校验、加密敏感字段并落库；敏感字段传空或回传掩码时保留原值。
func (s *Store) SaveNotifyConfig(in NotifyConfig) error {
	old, _ := s.GetNotifyConfig()
	keepSecret := func(newV, oldV string) string {
		if newV == "" || newV == MaskSecret(oldV) {
			return oldV
		}
		return newV
	}
	in.AIAPIKey = keepSecret(in.AIAPIKey, old.AIAPIKey)
	in.WeComWebhook = keepSecret(in.WeComWebhook, old.WeComWebhook)
	in.WeComSecret = keepSecret(in.WeComSecret, old.WeComSecret)
	in.TGBotToken = keepSecret(in.TGBotToken, old.TGBotToken)

	// 校验与范围收敛
	if in.AIMaxChars <= 0 {
		in.AIMaxChars = 12000
	}
	if in.AIMaxChars > 0 && in.AIMaxChars < 1000 {
		in.AIMaxChars = 1000
	}
	if in.AIMaxChars > 50000 {
		in.AIMaxChars = 50000
	}
	if in.AITimeoutSec <= 0 {
		in.AITimeoutSec = 20
	}
	if in.AITimeoutSec > 300 {
		in.AITimeoutSec = 300
	}
	if !validOne(in.NormalMode, "summary", "full", "title_only", "none") {
		in.NormalMode = "summary"
	}
	if !validOne(in.OTPMode, "code_only", "code_and_summary", "none") {
		in.OTPMode = "code_only"
	}
	if !validOne(in.PromoMode, "none", "brief") {
		in.PromoMode = "none"
	}
	if !validOne(in.WeComMode, "webhook", "app") {
		in.WeComMode = "webhook"
	}
	if in.QuietStart == "" {
		in.QuietStart = "23:00"
	}
	if in.QuietEnd == "" {
		in.QuietEnd = "07:00"
	}
	if in.TGAPIBase == "" {
		in.TGAPIBase = "https://api.telegram.org"
	}
	if in.WeComToUser == "" {
		in.WeComToUser = "@all"
	}

	encOrEmpty := func(v string) string {
		if v == "" {
			return ""
		}
		e, err := s.Cipher.Encrypt(v)
		if err != nil {
			return ""
		}
		return e
	}
	var accIDs []string
	for _, id := range in.AccountIDs {
		accIDs = append(accIDs, strconv.FormatInt(id, 10))
	}
	kv := map[string]string{
		"notify.ai_enabled":       bstr(in.AIEnabled),
		"notify.ai_base_url":      in.AIBaseURL,
		"notify.ai_api_key":       encOrEmpty(in.AIAPIKey),
		"notify.ai_model":         in.AIModel,
		"notify.ai_timeout_sec":   strconv.Itoa(in.AITimeoutSec),
		"notify.ai_max_chars":     strconv.Itoa(in.AIMaxChars),
		"notify.ai_strip_quotes":  bstr(in.AIStripQuotes),
		"notify.ai_custom_prompt": in.AICustomPrompt,
		"notify.ai_use_proxy":     bstr(in.AIUseProxy),
		"notify.normal_mode":      in.NormalMode,
		"notify.otp_mode":         in.OTPMode,
		"notify.promo_mode":       in.PromoMode,
		"notify.notify_enabled":   bstr(in.NotifyEnabled),
		"notify.account_ids":      strings.Join(accIDs, ","),
		"notify.quiet_enabled":    bstr(in.QuietEnabled),
		"notify.quiet_start":      in.QuietStart,
		"notify.quiet_end":        in.QuietEnd,
		"notify.otp_bypass_quiet": bstr(in.OTPBypassQuiet),
		"notify.wecom_enabled":    bstr(in.WeComEnabled),
		"notify.wecom_mode":       in.WeComMode,
		"notify.wecom_webhook":    encOrEmpty(in.WeComWebhook),
		"notify.wecom_corp_id":    in.WeComCorpID,
		"notify.wecom_agent_id":   in.WeComAgentID,
		"notify.wecom_secret":     encOrEmpty(in.WeComSecret),
		"notify.wecom_to_user":    in.WeComToUser,
		"notify.tg_enabled":       bstr(in.TGEnabled),
		"notify.tg_bot_token":     encOrEmpty(in.TGBotToken),
		"notify.tg_chat_id":       in.TGChatID,
		"notify.tg_api_base":      in.TGAPIBase,
		"notify.tg_use_proxy":     bstr(in.TGUseProxy),
	}
	return s.kvSetMany(kv)
}

func validOne(v string, allowed ...string) bool {
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(v), a) {
			return true
		}
	}
	return false
}

// MarkMessageNotified 原子标记已推送；返回 true 表示本次抢到（未被其它流程推送过）。
func (s *Store) MarkMessageNotified(msgID int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE messages SET notified=1 WHERE id=? AND COALESCE(notified,0)=0`, msgID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}
