// Package translate 提供可插拔的邮件翻译后端。
// 默认使用 Google 翻译的公开接口（translate.google.com/translate_a），失败回退 MyMemory。
// 也可配置自建 LibreTranslate（隐私友好）或 DeepL。
package translate

import (
	"bytes"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"moormail/internal/mail"
)

type Config struct {
	Provider string // google | libre | deepl | mymemory | ""(禁用)
	URL      string // libre: 基础地址，如 http://127.0.0.1:5000
	Key      string // libre/deepl 的 API Key
	Proxy    string // 出站代理（复用邮箱代理）
}

func DetectLang(t string) string { return detectLang(t) }

func detectLang(t string) string {
	var han, kana, hang, cyr int
	for _, r := range t {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			kana++
		case unicode.Is(unicode.Hangul, r):
			hang++
		case unicode.Is(unicode.Cyrillic, r):
			cyr++
		}
	}
	switch {
	case kana > 0:
		return "ja"
	case hang > 0:
		return "ko"
	case han > 0:
		return "zh-CN"
	case cyr > 0:
		return "ru"
	}
	return "en"
}

func httpClient(proxy string) *http.Client {
	tr := &http.Transport{}
	if p := strings.TrimSpace(proxy); p != "" && !strings.EqualFold(p, "direct") {
		if d, err := mail.NewDialer(p); err == nil {
			tr.DialContext = d.DialContext
		}
	}
	return &http.Client{Timeout: 4 * time.Second, Transport: tr}
}

// Translate 返回译文与检测到的源语言（自动分块，兼容长邮件）。
func Translate(cfg Config, text, to, from string) (string, string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", fmt.Errorf("没有可翻译的文本")
	}
	if len([]rune(text)) > 60000 {
		text = string([]rune(text)[:60000])
	}
	if to == "" {
		to = "zh-CN"
	}
	chunks := splitChunks(text, 450)
	var out []string
	det := ""
	for _, ch := range chunks {
		if strings.TrimSpace(ch) == "" {
			out = append(out, ch)
			continue
		}
		t, d, err := translateRace(cfg, ch, to, from)
		if err != nil {
			return "", "", err
		}
		if det == "" {
			det = d
		}
		out = append(out, t)
	}
	return strings.Join(out, "\n"), det, nil
}

func splitChunks(text string, max int) []string {
	var chunks []string
	for _, para := range strings.Split(text, "\n") {
		para = strings.TrimRight(para, "\r")
		r := []rune(para)
		for len(r) > max {
			chunks = append(chunks, string(r[:max]))
			r = r[max:]
		}
		chunks = append(chunks, string(r))
	}
	if len(chunks) == 0 {
		chunks = []string{text}
	}
	return chunks
}

func translateChunk(cfg Config, text, to, from string) (string, string, error) {
	prov := strings.ToLower(strings.TrimSpace(cfg.Provider))
	switch prov {
	case "libre":
		return libre(cfg, text, to, from)
	case "deepl":
		return deepl(cfg, text, to, from)
	case "mymemory":
		return myMemory(cfg, text, to, from)
	case "", "google":
		return google(cfg, text, to, from)
	default:
		return "", "", fmt.Errorf("不支持的翻译服务: %s", prov)
	}
}

func google(cfg Config, text, to, from string) (string, string, error) {
	if from == "" || from == "auto" {
		from = "auto"
	}
	q := url.QueryEscape(text)
	sl := url.QueryEscape(from)
	tl := url.QueryEscape(to)
	var b []byte
	var err error
	for _, host := range []string{"https://translate.google.com"} {
		u := host + "/translate_a/single?client=gtx&dt=t&sl=" + sl + "&tl=" + tl + "&q=" + q
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0")
		var resp *http.Response
		resp, err = httpClient(cfg.Proxy).Do(req)
		if err != nil {
			continue
		}
		bb, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == 200 && len(bb) > 2 {
			b = bb
			err = nil
			break
		}
	}
	if err != nil {
		return "", "", err
	}
	if len(b) == 0 {
		return "", "", fmt.Errorf("google 翻译无响应")
	}
	var raw []interface{}
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) < 1 {
		return "", "", fmt.Errorf("google 翻译响应解析失败")
	}
	var sb strings.Builder
	if segs, ok := raw[0].([]interface{}); ok {
		for _, s := range segs {
			if arr, ok := s.([]interface{}); ok && len(arr) > 0 {
				if t, ok := arr[0].(string); ok {
					sb.WriteString(t)
				}
			}
		}
	}
	det := ""
	if len(raw) > 2 {
		if d, ok := raw[2].(string); ok {
			det = d
		}
	}
	out := sb.String()
	if sb.Len() == 0 || strings.Contains(strings.ToUpper(out), "PLEASE SELECT TWO DISTINCT") {
		return "", det, fmt.Errorf("google 翻译结果为空")
	}
	return out, det, nil
}

func myMemory(cfg Config, text, to, from string) (string, string, error) {
	src := from
	if src == "" || src == "auto" {
		src = detectLang(text)
	}
	if strings.EqualFold(src, to) {
		src = "en"
	}
	u := "https://api.mymemory.translated.net/get?q=" + url.QueryEscape(text) + "&langpair=" + url.QueryEscape(src+"|"+to)
	resp, err := httpClient(cfg.Proxy).Get(u)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var r struct {
		ResponseData struct {
			TranslatedText string `json:"translatedText"`
		} `json:"responseData"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.ResponseData.TranslatedText == "" {
		return "", "", fmt.Errorf("MyMemory 翻译失败")
	}
	up := strings.ToUpper(r.ResponseData.TranslatedText)
	if strings.Contains(up, "QUERY LENGTH") || strings.Contains(up, "PLEASE SELECT TWO DISTINCT") || strings.Contains(up, "MYMEMORY WARNING") {
		return "", "", fmt.Errorf("MyMemory: %s", r.ResponseData.TranslatedText)
	}
	return r.ResponseData.TranslatedText, src, nil
}

func libreTarget(to string) string {
	switch to {
	case "zh-CN", "zh-TW":
		return "zh"
	}
	if i := strings.IndexByte(to, '-'); i > 0 {
		return to[:i]
	}
	return to
}

func libre(cfg Config, text, to, from string) (string, string, error) {
	if cfg.URL == "" {
		return "", "", fmt.Errorf("未配置 LibreTranslate 地址")
	}
	form := url.Values{}
	form.Set("q", text)
	form.Set("source", func() string {
		if from == "" {
			return "auto"
		}
		return from
	}())
	form.Set("target", libreTarget(to))
	form.Set("format", "text")
	if cfg.Key != "" {
		form.Set("api_key", cfg.Key)
	}
	endpoint := strings.TrimRight(cfg.URL, "/") + "/translate"
	resp, err := httpClient(cfg.Proxy).PostForm(endpoint, form)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var r struct {
		TranslatedText   string `json:"translatedText"`
		DetectedLanguage struct {
			Language string `json:"language"`
		} `json:"detectedLanguage"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.TranslatedText == "" {
		return "", "", fmt.Errorf("LibreTranslate 返回异常: %s", string(b))
	}
	return r.TranslatedText, r.DetectedLanguage.Language, nil
}

func deepl(cfg Config, text, to, from string) (string, string, error) {
	if cfg.Key == "" {
		return "", "", fmt.Errorf("未配置 DeepL Key")
	}
	endpoint := "https://api.deepl.com/v2/translate"
	if strings.HasSuffix(strings.TrimSpace(cfg.Key), ":fx") {
		endpoint = "https://api-free.deepl.com/v2/translate"
	}
	form := url.Values{}
	form.Set("text", text)
	form.Set("target_lang", strings.ToUpper(strings.Split(to, "-")[0]))
	if from != "" && from != "auto" {
		form.Set("source_lang", strings.ToUpper(from))
	}
	req, _ := http.NewRequest("POST", endpoint, bytes.NewBufferString(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "DeepL-Auth-Key "+cfg.Key)
	resp, err := httpClient(cfg.Proxy).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var r struct {
		Translations []struct {
			DetectedSourceLanguage string `json:"detected_source_language"`
			Text                   string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(b, &r); err != nil || len(r.Translations) == 0 {
		return "", "", fmt.Errorf("DeepL 返回异常: %s", string(b))
	}
	return r.Translations[0].Text, r.Translations[0].DetectedSourceLanguage, nil
}

// ---------- 并发竞速 + 缓存 + HTML 保结构翻译 ----------

var (
	cacheMu sync.Mutex
	cache   = map[string]string{}
)

func cacheGet(to, text string) (string, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	v, ok := cache[to+"\x00"+text]
	return v, ok
}
func cachePut(to, text, val string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if len(cache) < 5000 {
		cache[to+"\x00"+text] = val
	}
}

// translateRace：Google 与 MyMemory 并发竞速，先成功者胜出（Google 可用时质量更高，不可用时也快）。
func translateRace(cfg Config, text, to, from string) (string, string, error) {
	if v, ok := cacheGet(to, text); ok {
		return v, "", nil
	}
	t, d, err := translateSimple(cfg, text, to, from)
	if err == nil && strings.TrimSpace(t) != "" {
		cachePut(to, text, t)
	}
	return t, d, err
}

// aa1：容器内可达的免费有道代理（中英自动互译，无需 Key）。
func aa1(cfg Config, text, to, from string) (string, string, error) {
	u := "https://v.api.aa1.cn/api/api-fanyi-yd/index.php?type=3&msg=" + url.QueryEscape(text)
	resp, err := httpClient(cfg.Proxy).Get(u)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var r struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &r); err != nil || strings.TrimSpace(r.Text) == "" {
		return "", "", fmt.Errorf("aa1 翻译失败")
	}
	return r.Text, detectLang(text), nil
}

// translateSimple：Google 优先，失败单次回退 MyMemory（不并发狂刷，避免限流/限额）。
func translateSimple(cfg Config, text, to, from string) (string, string, error) {
	prov := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if prov == "" || prov == "none" || prov == "off" || prov == "disabled" {
		return "", "", fmt.Errorf("翻译未启用（TRANSLATE_PROVIDER 未配置或已关闭）")
	}
	if prov == "aa1" {
		det := detectLang(text)
		toZh := strings.HasPrefix(to, "zh")
		toEn := strings.HasPrefix(to, "en")
		if (toZh && det != "zh-CN") || (toEn && det == "zh-CN") {
			if t, d, e := aa1(cfg, text, to, from); e == nil && strings.TrimSpace(t) != "" {
				return t, d, nil
			}
		}
		// 其它语言或同语种：回退 google / mymemory
		if t, d, e := google(cfg, text, to, from); e == nil && strings.TrimSpace(t) != "" {
			return t, d, nil
		}
		if t, d, e := myMemory(cfg, text, to, from); e == nil {
			return t, d, nil
		}
		return "", "", fmt.Errorf("翻译服务暂时不可用")
	}
	if prov == "" || prov == "google" {
		t, d, e := google(cfg, text, to, from)
		if e == nil && strings.TrimSpace(t) != "" {
			return t, d, nil
		}
		if t2, d2, e2 := myMemory(cfg, text, to, from); e2 == nil {
			return t2, d2, nil
		}
		return "", "", e
	}
	return translateChunk(cfg, text, to, from)
}

type htmlSeg struct {
	isTag bool
	s     string
}

func tokenizeHTML(html string) []htmlSeg {
	var segs []htmlSeg
	i := 0
	for i < len(html) {
		if html[i] == '<' {
			j := strings.IndexByte(html[i:], '>')
			if j < 0 {
				segs = append(segs, htmlSeg{false, html[i:]})
				break
			}
			segs = append(segs, htmlSeg{true, html[i : i+j+1]})
			i += j + 1
		} else {
			j := strings.IndexByte(html[i:], '<')
			if j < 0 {
				segs = append(segs, htmlSeg{false, html[i:]})
				break
			}
			segs = append(segs, htmlSeg{false, html[i : i+j]})
			i += j
		}
	}
	return segs
}

func translatableText(t string) bool {
	letters := 0
	for _, r := range t {
		if unicode.IsLetter(r) {
			letters++
			if letters >= 2 {
				return true
			}
		}
	}
	return false
}

// TranslateHTML 翻译 HTML 正文中的文本节点，保留标签/图片/排版（格式不变）。
func TranslateHTML(cfg Config, html, to, from string) (string, string, error) {
	if strings.TrimSpace(html) == "" {
		return "", "", fmt.Errorf("没有可翻译的内容")
	}
	if len([]rune(html)) > 400000 {
		html = string([]rune(html)[:400000])
	}
	segs := tokenizeHTML(html)
	type node struct {
		idx  int
		text string
	}
	var nodes []node
	skip := 0
	for i, sg := range segs {
		if sg.isTag {
			low := strings.ToLower(strings.TrimSpace(sg.s))
			if strings.HasPrefix(low, "<style") || strings.HasPrefix(low, "<script") || strings.HasPrefix(low, "<head") {
				skip++
			} else if strings.HasPrefix(low, "</style") || strings.HasPrefix(low, "</script") || strings.HasPrefix(low, "</head") {
				if skip > 0 {
					skip--
				}
			}
			continue
		}
		if skip > 0 {
			continue
		}
		if translatableText(sg.s) {
			nodes = append(nodes, node{i, sg.s})
		}
	}
	if len(nodes) == 0 {
		return html, "", nil
	}
	reassemble := func() string {
		var out strings.Builder
		out.Grow(len(html) + 64)
		for _, sg := range segs {
			out.WriteString(sg.s)
		}
		return out.String()
	}

	// 快路径：用 ⟦k⟧ 占位符把全部文本节点拼成一整段，只做少量调用（Google/Libre 会保留占位符）。
	var sb strings.Builder
	for k, n := range nodes {
		sb.WriteString("⟦")
		sb.WriteString(strconv.Itoa(k))
		sb.WriteString("⟧")
		sb.WriteString(n.text)
		sb.WriteString("\n")
	}
	markerOut := map[int]string{}
	det := ""
	okChunks := 0
	for _, ch := range chunkByLines(sb.String(), 1200) {
		out, d, err := translateSimple(cfg, ch, to, from)
		if err != nil {
			continue
		}
		if det == "" {
			det = d
		}
		parseMarkers(out, markerOut)
		okChunks++
	}
	mapped := 0
	for k := range nodes {
		if v, ok := markerOut[k]; ok && strings.TrimSpace(v) != "" {
			mapped++
		}
	}
	if okChunks > 0 && mapped >= len(nodes)*6/10 {
		for k, n := range nodes {
			if v, ok := markerOut[k]; ok && strings.TrimSpace(v) != "" {
				segs[n.idx].s = stdhtml.EscapeString(v)
			}
		}
		return reassemble(), det, nil
	}

	// 兜底：逐文本节点并发翻译（aa1 等不保留占位符的服务）。
	results := make([]string, len(nodes))
	var det2 string
	var detOnce sync.Once
	var okCount int32
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for k := range nodes {
		wg.Add(1)
		sem <- struct{}{}
		go func(k int) {
			defer wg.Done()
			defer func() { <-sem }()
			t, d, err := translateRace(cfg, nodes[k].text, to, from)
			if err != nil || strings.TrimSpace(t) == "" {
				results[k] = nodes[k].text
				return
			}
			results[k] = t
			atomic.AddInt32(&okCount, 1)
			if d != "" {
				detOnce.Do(func() { det2 = d })
			}
		}(k)
	}
	wg.Wait()
	if okCount == 0 {
		return "", "", fmt.Errorf("翻译服务暂时不可用")
	}
	for k, n := range nodes {
		segs[n.idx].s = stdhtml.EscapeString(results[k])
	}
	return reassemble(), det2, nil
}

var markerRe = regexp.MustCompile(`⟦(\d+)⟧`)

func parseMarkers(s string, m map[int]string) {
	locs := markerRe.FindAllStringSubmatchIndex(s, -1)
	for i, loc := range locs {
		start := loc[1]
		end := len(s)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		idx, _ := strconv.Atoi(s[loc[2]:loc[3]])
		txt := strings.Trim(s[start:end], "\n")
		m[idx] = txt
	}
}

func chunkByLines(s string, max int) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.SplitAfter(s, "\n") {
		if cur.Len()+len(line) > max && cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
		cur.WriteString(line)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
