package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"moormail/internal/store"
)

const wecomBase = "https://qyapi.weixin.qq.com"

var (
	wecomTokenMu  sync.Mutex
	wecomToken    string
	wecomTokenKey string
	wecomTokenExp time.Time
)

func wecomAccessToken(ctx context.Context, corpID, secret string) (string, error) {
	wecomTokenMu.Lock()
	defer wecomTokenMu.Unlock()
	key := corpID + "|" + secret
	if wecomToken != "" && wecomTokenKey == key && time.Now().Before(wecomTokenExp.Add(-5*time.Minute)) {
		return wecomToken, nil
	}
	u := wecomBase + "/cgi-bin/gettoken?corpid=" + urlQuery(corpID) + "&corpsecret=" + urlQuery(secret)
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	resp, err := newHTTPClient(15*time.Second, false).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", fmt.Errorf("企微 gettoken 解析失败")
	}
	if r.ErrCode != 0 || r.AccessToken == "" {
		return "", fmt.Errorf("企微 gettoken 失败: %d %s", r.ErrCode, r.ErrMsg)
	}
	wecomToken = r.AccessToken
	wecomTokenKey = key
	wecomTokenExp = time.Now().Add(time.Duration(r.ExpiresIn) * time.Second)
	return wecomToken, nil
}

func urlQuery(s string) string { return url.QueryEscape(s) }

func postJSON(ctx context.Context, client *http.Client, u string, payload any) ([]byte, error) {
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rb, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return rb, nil
}

// SendWeCom 发送企业微信消息（webhook 或自建应用）。
func SendWeCom(ctx context.Context, cfg store.NotifyConfig, content string) error {
	client := newHTTPClient(20*time.Second, false)
	if cfg.WeComMode == "app" {
		if cfg.WeComCorpID == "" || cfg.WeComSecret == "" || cfg.WeComAgentID == "" {
			return fmt.Errorf("企微应用参数不完整")
		}
		token, err := wecomAccessToken(ctx, cfg.WeComCorpID, cfg.WeComSecret)
		if err != nil {
			return err
		}
		agentID, _ := strconv.Atoi(cfg.WeComAgentID)
		// 自建应用改用 text（兼容个人微信插件接收；webhook 仍用 markdown）
		payload := map[string]any{
			"touser":  cfg.WeComToUser,
			"msgtype": "text",
			"agentid": agentID,
			"text":    map[string]string{"content": content},
		}
		rb, err := postJSON(ctx, client, wecomBase+"/cgi-bin/message/send?access_token="+token, payload)
		if err != nil {
			return err
		}
		var r struct {
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		}
		_ = json.Unmarshal(rb, &r)
		if r.ErrCode != 0 {
			return fmt.Errorf("企微发送失败: %d %s", r.ErrCode, r.ErrMsg)
		}
		return nil
	}
	// webhook
	if cfg.WeComWebhook == "" {
		return fmt.Errorf("企微 webhook 未配置")
	}
	payload := map[string]any{
		"msgtype":  "markdown",
		"markdown": map[string]string{"content": content},
	}
	rb, err := postJSON(ctx, client, cfg.WeComWebhook, payload)
	if err != nil {
		return err
	}
	var r struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	_ = json.Unmarshal(rb, &r)
	if r.ErrCode != 0 {
		return fmt.Errorf("企微 webhook 发送失败: %d %s", r.ErrCode, r.ErrMsg)
	}
	return nil
}

// SendTelegram 发送 Telegram 消息（HTML parse_mode）。
func SendTelegram(ctx context.Context, cfg store.NotifyConfig, htmlContent string) error {
	if cfg.TGBotToken == "" || cfg.TGChatID == "" {
		return fmt.Errorf("Telegram Bot Token / Chat ID 未配置")
	}
	base := strings.TrimRight(cfg.TGAPIBase, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	client := newHTTPClient(20*time.Second, cfg.TGUseProxy)
	payload := map[string]any{
		"chat_id":                  cfg.TGChatID,
		"text":                     htmlContent,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	rb, err := postJSON(ctx, client, base+"/bot"+cfg.TGBotToken+"/sendMessage", payload)
	if err != nil {
		return fmt.Errorf("Telegram 发送失败: %w", err)
	}
	var r struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(rb, &r)
	if !r.OK {
		return fmt.Errorf("Telegram 发送失败: %s", r.Description)
	}
	return nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// RenderNotification 按分类与策略生成企微(markdown)/Telegram(HTML) 文案；skip 表示按策略不推送。
func RenderNotification(cfg store.NotifyConfig, res *AnalysisResult, acc *store.Account, msg *store.Message) (wecom, tg string, skip bool) {
	email := ""
	if acc != nil {
		email = acc.Email
	}
	from := strings.TrimSpace(msg.FromAddr)
	if strings.TrimSpace(msg.FromName) != "" {
		from = strings.TrimSpace(msg.FromName) + " <" + strings.TrimSpace(msg.FromAddr) + ">"
	}
	subject := msg.Subject
	switch res.Category {
	case "otp":
		if cfg.OTPMode == "none" {
			return "", "", true
		}
		service := res.Service
		if service == "" {
			service = from
		}
		wl := []string{"🔐 验证码通知", "平台：" + service, "验证码：" + res.Code, "邮箱：" + email}
		tl := []string{"🔐 验证码通知", "平台：" + html.EscapeString(service), "验证码：<code>" + html.EscapeString(res.Code) + "</code>", "邮箱：" + html.EscapeString(email)}
		if cfg.OTPMode == "code_and_summary" && strings.TrimSpace(res.Summary) != "" {
			wl = append(wl, "摘要："+res.Summary)
			tl = append(tl, "摘要："+html.EscapeString(res.Summary))
		}
		return strings.Join(wl, "\n"), strings.Join(tl, "\n"), false
	case "promo_spam":
		if cfg.PromoMode != "brief" {
			return "", "", true
		}
		plain := "🏷 推广/订阅 · " + from + "：" + subject
		return plain, "🏷 推广/订阅 · " + html.EscapeString(from) + "：" + html.EscapeString(subject), false
	default: // normal
		switch cfg.NormalMode {
		case "none":
			return "", "", true
		case "title_only":
			w := "📧 新邮件 · " + email + "\n发件人：" + from + "\n主题：" + subject
			t := "📧 新邮件 · " + html.EscapeString(email) + "\n发件人：" + html.EscapeString(from) + "\n主题：" + html.EscapeString(subject)
			return w, t, false
		case "full":
			body := msg.BodyText
			if strings.TrimSpace(body) == "" {
				body = res.Summary
			}
			body = truncateRunes(body, 2000)
			w := "📧 新邮件 · " + email + "\n发件人：" + from + "\n主题：" + subject + "\n正文：" + body
			t := "📧 新邮件 · " + html.EscapeString(email) + "\n发件人：" + html.EscapeString(from) + "\n主题：" + html.EscapeString(subject) + "\n正文：" + html.EscapeString(body)
			return w, t, false
		default: // summary
			w := "📧 新邮件 · " + email + "\n发件人：" + from + "\n主题：" + subject + "\n要点：" + res.Summary
			t := "📧 新邮件 · " + html.EscapeString(email) + "\n发件人：" + html.EscapeString(from) + "\n主题：" + html.EscapeString(subject) + "\n要点：" + html.EscapeString(res.Summary)
			return w, t, false
		}
	}
}

// SendTest 发送一条测试通知。
func SendTest(ctx context.Context, cfg store.NotifyConfig, channel string) error {
	text := "✅ MoorMail 通知测试\n时间：" + time.Now().Format("2006-01-02 15:04:05")
	switch strings.ToLower(channel) {
	case "wecom":
		return SendWeCom(ctx, cfg, text)
	case "telegram", "tg":
		return SendTelegram(ctx, cfg, strings.ReplaceAll(text, "\n", "\n"))
	default:
		return fmt.Errorf("未知通知渠道: %s", channel)
	}
}
