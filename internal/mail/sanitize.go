package mail

import (
	"html"
	"net/url"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
)

var sanitizePolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	// 不再整块放行 style：改为仅放行安全排版样式，彻底阻断 background-image、
	// position、z-index、expression 等 CSS 覆盖/追踪像素向量。
	p.AllowAttrs("width", "height", "align", "valign", "colspan", "rowspan", "cellpadding", "cellspacing", "border", "bgcolor", "color").
		OnElements("table", "td", "tr", "th", "tbody", "thead", "tfoot", "img", "div", "p", "span", "font", "center")
	p.AllowStyles(
		"color", "background-color",
		"font-size", "font-family", "font-weight", "font-style",
		"text-align", "text-decoration", "text-indent", "text-transform", "text-shadow",
		"line-height", "letter-spacing", "white-space", "word-break", "word-wrap", "vertical-align",
		"margin", "margin-top", "margin-right", "margin-bottom", "margin-left",
		"padding", "padding-top", "padding-right", "padding-bottom", "padding-left",
		"border", "border-width", "border-style", "border-color", "border-collapse", "border-radius", "border-spacing",
		"border-top", "border-right", "border-bottom", "border-left",
		"width", "max-width", "min-width", "height", "max-height", "min-height",
	).Globally()
	p.AllowAttrs("class").Globally()
	p.AllowAttrs("alt", "title", "src").OnElements("img")
	// 仅允许安全协议；data: 仅限内联图片（避免 data:text/html 之类 XSS 载体）。
	p.AllowURLSchemes("http", "https", "mailto", "cid")
	p.AllowURLSchemeWithCustomPolicy("data", func(u *url.URL) bool {
		s := strings.ToLower(u.String())
		return strings.HasPrefix(s, "data:image/png") ||
			strings.HasPrefix(s, "data:image/jpeg") ||
			strings.HasPrefix(s, "data:image/jpg") ||
			strings.HasPrefix(s, "data:image/gif") ||
			strings.HasPrefix(s, "data:image/webp")
	})
	return p
}()

// SanitizeHTML 用白名单策略清洗来信 HTML，移除脚本、事件属性、危险协议等。
func SanitizeHTML(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return sanitizePolicy.Sanitize(s)
}

var (
	tagRe   = regexp.MustCompile(`(?s)<[^>]*>`)
	blockRe = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>|<script[^>]*>.*?</script>|<head[^>]*>.*?</head>|<title[^>]*>.*?</title>|<!--.*?-->|<!\[CDATA\[.*?\]\]>`)
	// 纯文本里直接泄漏的 CSS：注释 /*...*/ 与选择器规则 body{margin:0}
	cssCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssRuleRe    = regexp.MustCompile(`(?is)[^{}<>]{0,240}\{[^{}]*\}`)
)

// StripCSSBlocks 整块移除 style/script/head/title 标签、HTML 注释、CSS 注释与 CSS 规则，
// 用于在生成摘要前杜绝 `body{margin:0}` / `/** Google webfonts */` 之类 CSS/注释泄漏。
func StripCSSBlocks(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	s = blockRe.ReplaceAllString(s, " ")
	s = cssCommentRe.ReplaceAllString(s, " ")
	for i := 0; i < 6; i++ {
		t := cssRuleRe.ReplaceAllString(s, " ")
		if t == s {
			break
		}
		s = t
	}
	return s
}

// HTMLToText 把 HTML 转成纯文本，用于摘要与全文检索（先移除 style/script/head/注释，再剥标签折叠空白）。
func HTMLToText(s string) string {
	s = StripCSSBlocks(s)
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.Join(strings.Fields(s), " ")
}

// Snippet 截取前 n 个字符作为摘要。
func Snippet(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}
