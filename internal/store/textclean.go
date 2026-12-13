package store

import (
	"html"
	"regexp"
	"strings"
)

var (
	noiseBlockRe  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>|<script[^>]*>.*?</script>|<head[^>]*>.*?</head>|<title[^>]*>.*?</title>|<!--.*?-->|<!\[CDATA\[.*?\]\]>`)
	noiseTagRe    = regexp.MustCompile(`(?s)<[^>]*>`)
	noiseCssCmtRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	noiseCssRule  = regexp.MustCompile(`(?is)[^{}<>]{0,240}\{[^{}]*\}`)
	noiseAtMedia  = regexp.MustCompile(`(?is)@media[^{}]*`)
	noiseOgsc     = regexp.MustCompile(`(?is)\[data-ogsc\][^{};]*`)
)

func cleanNoiseText(s string) string {
	s = noiseBlockRe.ReplaceAllString(s, " ")
	s = noiseCssCmtRe.ReplaceAllString(s, " ")
	for i := 0; i < 6; i++ {
		t := noiseCssRule.ReplaceAllString(s, " ")
		if t == s {
			break
		}
		s = t
	}
	s = noiseAtMedia.ReplaceAllString(s, " ")
	s = noiseOgsc.ReplaceAllString(s, " ")
	s = noiseTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.Join(strings.Fields(s), " ")
}

func snippet140(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 140 {
		return string(r[:140]) + "…"
	}
	return string(r)
}

// CleanMessageTextNoise 一次性清理历史邮件里残留的 CSS/注释（如 body{margin:0}、Google webfonts 注释），
// 只针对命中可疑特征的少量行，重算 body_text 与 snippet。幂等。
func (s *Store) CleanMessageTextNoise() (int, error) {
	type rec struct {
		id         int64
		body, snip string
		html       string
	}
	var list []rec
	rows, err := s.db.Query(`SELECT id, COALESCE(body_text,''), COALESCE(snippet,''), COALESCE(body_html,'') FROM messages
WHERE body_text LIKE '%<style%' OR body_text LIKE '%</style%' OR body_text LIKE '%<!--%'
   OR body_text LIKE '%@media%' OR body_text LIKE '%[data-ogsc]%'
   OR snippet LIKE '%{%' OR snippet LIKE '%/*%' OR snippet LIKE '%<style%'
   OR snippet LIKE '%@media%' OR snippet LIKE '%[data-ogsc]%'`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var r rec
		if rows.Scan(&r.id, &r.body, &r.snip, &r.html) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	changed := 0
	for _, r := range list {
		nb := cleanNoiseText(r.body)
		if strings.TrimSpace(nb) == "" && r.html != "" {
			// 纯文本 part 本身就是 CSS 时，回退从 HTML 清洗出正文
			nb = cleanNoiseText(r.html)
		}
		ns := snippet140(nb)
		if nb == r.body && ns == r.snip {
			continue
		}
		if _, e := s.db.Exec(`UPDATE messages SET body_text=?, snippet=? WHERE id=?`, nb, ns, r.id); e == nil {
			changed++
		}
	}
	return changed, nil
}
