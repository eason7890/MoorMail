package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"moormail/internal/mail"
	"moormail/internal/store"
)

// MailInput 是送审的邮件内容。
type MailInput struct {
	AccountEmail string
	From         string
	Subject      string
	BodyText     string
	BodyHTML     string
	Date         int64
}

// AnalysisResult 是 AI/降级分析结果。
type AnalysisResult struct {
	Category    string   `json:"category"` // otp | normal | promo_spam
	Code        string   `json:"code"`
	Service     string   `json:"service"`
	Summary     string   `json:"summary"`
	ActionItems []string `json:"action_items"`
}

// InputFromMessage 由入库邮件构造送审输入。
func InputFromMessage(acc *store.Account, msg *store.Message) MailInput {
	email := ""
	if acc != nil {
		email = acc.Email
	}
	from := strings.TrimSpace(msg.FromAddr)
	if strings.TrimSpace(msg.FromName) != "" {
		from = strings.TrimSpace(msg.FromName) + " <" + strings.TrimSpace(msg.FromAddr) + ">"
	}
	return MailInput{
		AccountEmail: email,
		From:         from,
		Subject:      msg.Subject,
		BodyText:     msg.BodyText,
		BodyHTML:     msg.BodyHTML,
		Date:         msg.Date,
	}
}

var quoteMarkerRe = regexp.MustCompile(`(?i)^(>+|-{2,}\s*(original message|原始邮件|转发的邮件|转发邮件).*|on .+ wrote:.*|在 .+ 写道.*)$`)

// stripQuotes 截去历史回复引用区（从首个引用标记行开始）。
func stripQuotes(text string) string {
	lines := strings.Split(text, "\n")
	for i, ln := range lines {
		if quoteMarkerRe.MatchString(strings.TrimSpace(ln)) {
			return strings.Join(lines[:i], "\n")
		}
	}
	return text
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// Preprocess 生成送审纯文本：去 style/script → 去引用 → 按 rune 安全截断到 AIMaxChars。
func Preprocess(cfg store.NotifyConfig, in MailInput) string {
	text := in.BodyText
	if strings.TrimSpace(text) == "" && in.BodyHTML != "" {
		text = mail.HTMLToText(in.BodyHTML)
	}
	text = mail.StripCSSBlocks(text)
	if cfg.AIStripQuotes {
		text = stripQuotes(text) // 先按行剥离引用，再折叠空白
	}
	text = collapse(text)
	max := cfg.AIMaxChars
	if max <= 0 {
		max = 12000
	}
	if max < 1000 {
		max = 1000
	}
	if max > 50000 {
		max = 50000
	}
	r := []rune(text)
	if len(r) > max {
		text = string(r[:max])
	}
	return text
}

func newHTTPClient(timeout time.Duration, useProxy bool) *http.Client {
	tr := &http.Transport{}
	if useProxy {
		if p := strings.TrimSpace(mail.CurrentProxy()); p != "" && !strings.EqualFold(p, "direct") && !strings.EqualFold(p, "none") {
			if d, err := mail.NewDialer(p); err == nil {
				tr.DialContext = d.DialContext
			}
		}
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

// StripCodeFence 去掉模型可能包裹的 ```json ... ``` 代码块。
func StripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

// ParseAnalysisJSON 解析并用白名单规整分类。
func ParseAnalysisJSON(content string) (*AnalysisResult, error) {
	content = StripCodeFence(content)
	var res AnalysisResult
	if err := json.Unmarshal([]byte(content), &res); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(res.Category)) {
	case "otp":
		res.Category = "otp"
	case "promo_spam", "promo", "spam":
		res.Category = "promo_spam"
	default:
		res.Category = "normal"
	}
	return &res, nil
}

// Analyze 调用 OpenAI 兼容接口做完整分析。
func Analyze(ctx context.Context, cfg store.NotifyConfig, in MailInput) (*AnalysisResult, error) {
	if !cfg.AIEnabled {
		return nil, fmt.Errorf("AI 未启用")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.AIBaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("AI BaseURL 未配置")
	}
	body := Preprocess(cfg, in)
	sys := "你是专业的邮件分析助手。请阅读邮件并只返回一个 JSON 对象，不要任何多余文字，字段：category(只能是 otp/normal/promo_spam)、code(验证码，没有则空串)、service(平台/服务名)、summary(完整提炼核心内容、关键数据、时间、待办要点)、action_items(字符串数组，可空)。"
	if strings.TrimSpace(cfg.AICustomPrompt) != "" {
		sys = strings.TrimSpace(cfg.AICustomPrompt) + " 只返回 JSON，字段：category、code、service、summary、action_items。"
	}
	user := fmt.Sprintf("发件人: %s\n主题: %s\n正文:\n%s", in.From, in.Subject, body)
	payload := map[string]any{
		"model":       cfg.AIModel,
		"temperature": 0.1,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": user},
		},
	}
	b, _ := json.Marshal(payload)
	timeout := time.Duration(cfg.AITimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	client := newHTTPClient(timeout, cfg.AIUseProxy)
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.AIAPIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.AIAPIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("AI 接口 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rb)))
	}
	var cr struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rb, &cr); err != nil || len(cr.Choices) == 0 {
		return nil, fmt.Errorf("AI 响应解析失败")
	}
	return ParseAnalysisJSON(cr.Choices[0].Message.Content)
}

var (
	otpKeywordRe = regexp.MustCompile(`(?i)(验证码|校验码|动态码|verification\s*code|passcode|\botp\b)`)
	otpCodeRe    = regexp.MustCompile(`(?i)(?:验证码|校验码|动态码|verification\s*code|passcode|\botp\b)[^0-9]{0,24}(\d{4,8})`)
	promoRe      = regexp.MustCompile(`(?i)(退订|unsubscribe|促销|优惠券|限时折扣|newsletter|限时特惠|sale\b)`)
)

// FallbackAnalyze 本地正则降级分析（AI 关闭/失败/超时时使用，保证验证码零漏推）。
func FallbackAnalyze(in MailInput) *AnalysisResult {
	text := in.BodyText
	if strings.TrimSpace(text) == "" && in.BodyHTML != "" {
		text = mail.HTMLToText(in.BodyHTML)
	}
	text = collapse(mail.StripCSSBlocks(text))
	hay := in.Subject + "\n" + text
	res := &AnalysisResult{Category: "normal", Service: in.From}
	if otpKeywordRe.MatchString(hay) {
		if m := otpCodeRe.FindStringSubmatch(hay); len(m) >= 2 {
			res.Category = "otp"
			res.Code = m[1]
			res.Summary = "验证码：" + m[1]
			return res
		}
	}
	if promoRe.MatchString(hay) {
		res.Category = "promo_spam"
	}
	r := []rune(text)
	if len(r) > 160 {
		text = string(r[:160])
	}
	res.Summary = text
	if strings.TrimSpace(res.Summary) == "" {
		res.Summary = in.Subject
	}
	return res
}
