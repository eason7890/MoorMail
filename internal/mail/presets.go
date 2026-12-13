package mail

import "strings"

// Preset 描述一个主流邮箱服务商的连接参数。
type Preset struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Domains  []string `json:"domains"`
	IMAPHost string   `json:"imapHost"`
	IMAPPort int      `json:"imapPort"`
	IMAPSSL  bool     `json:"imapSSL"`
	SMTPHost string   `json:"smtpHost"`
	SMTPPort int      `json:"smtpPort"`
	SMTPSSL  bool     `json:"smtpSSL"`
	OAuth    bool     `json:"oauth"` // 是否推荐 OAuth2
	Note     string   `json:"note"`
}

// Presets 内置 21 个主流服务商预设，覆盖国内外常用邮箱。
var Presets = []Preset{
	{ID: "163", Name: "网易 163", Domains: []string{"163.com"}, IMAPHost: "imap.163.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.163.com", SMTPPort: 465, SMTPSSL: true, Note: "需在网页端开启 IMAP/SMTP 并使用授权码"},
	{ID: "126", Name: "网易 126", Domains: []string{"126.com"}, IMAPHost: "imap.126.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.126.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 并使用授权码"},
	{ID: "yeah", Name: "网易 yeah.net", Domains: []string{"yeah.net"}, IMAPHost: "imap.yeah.net", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.yeah.net", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 并使用授权码"},
	{ID: "qq", Name: "QQ 邮箱", Domains: []string{"qq.com"}, IMAPHost: "imap.qq.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.qq.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 并使用授权码"},
	{ID: "foxmail", Name: "Foxmail", Domains: []string{"foxmail.com"}, IMAPHost: "imap.qq.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.qq.com", SMTPPort: 465, SMTPSSL: true, Note: "使用 QQ 授权码"},
	{ID: "gmail", Name: "Gmail", Domains: []string{"gmail.com", "googlemail.com"}, IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.gmail.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启两步验证并使用应用专用密码"},
	{ID: "outlook", Name: "Outlook / Hotmail", Domains: []string{"outlook.com", "hotmail.com", "live.com", "msn.com"}, IMAPHost: "outlook.office365.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.office365.com", SMTPPort: 587, SMTPSSL: false, OAuth: true, Note: "微软已禁用基础认证，请使用 OAuth2 登录"},
	{ID: "sina", Name: "新浪邮箱", Domains: []string{"sina.com", "sina.cn"}, IMAPHost: "imap.sina.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.sina.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 服务"},
	{ID: "sohu", Name: "搜狐邮箱", Domains: []string{"sohu.com"}, IMAPHost: "imap.sohu.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.sohu.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 服务"},
	{ID: "139", Name: "中国移动 139", Domains: []string{"139.com"}, IMAPHost: "imap.139.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.139.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 服务"},
	{ID: "189", Name: "中国电信 189", Domains: []string{"189.cn"}, IMAPHost: "imap.189.cn", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.189.cn", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 服务"},
	{ID: "aliyun", Name: "阿里云邮箱", Domains: []string{"aliyun.com", "aliyun.cn"}, IMAPHost: "imap.aliyun.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.aliyun.com", SMTPPort: 465, SMTPSSL: true, Note: "企业邮箱请填写自定义域名参数"},
	{ID: "yahoo", Name: "Yahoo", Domains: []string{"yahoo.com", "yahoo.co.jp"}, IMAPHost: "imap.mail.yahoo.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.mail.yahoo.com", SMTPPort: 465, SMTPSSL: true, Note: "需生成应用专用密码"},
	{ID: "icloud", Name: "iCloud", Domains: []string{"icloud.com", "me.com", "mac.com"}, IMAPHost: "imap.mail.me.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.mail.me.com", SMTPPort: 587, SMTPSSL: false, Note: "需在 Apple ID 生成 App 专用密码"},
	{ID: "zoho", Name: "Zoho", Domains: []string{"zoho.com", "zohomail.com"}, IMAPHost: "imap.zoho.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.zoho.com", SMTPPort: 465, SMTPSSL: true, Note: ""},
	{ID: "yandex", Name: "Yandex", Domains: []string{"yandex.com", "yandex.ru"}, IMAPHost: "imap.yandex.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.yandex.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP 并生成应用密码"},
	{ID: "21cn", Name: "21CN", Domains: []string{"21cn.com"}, IMAPHost: "imap.21cn.com", IMAPPort: 993, IMAPSSL: true, SMTPHost: "smtp.21cn.com", SMTPPort: 465, SMTPSSL: true, Note: "需开启 IMAP/SMTP 服务"},
	{ID: "nodeseek", Name: "Nodeseek 邮箱 (@nodeseek.org)", Domains: []string{"nodeseek.org"}, IMAPHost: "mail.nodeseek.org", IMAPPort: 993, IMAPSSL: true, SMTPHost: "mail.nodeseek.org", SMTPPort: 465, SMTPSSL: true, Note: "用户名=完整邮箱地址，密码=后台生成的“应用密码”；IMAP 993/SSL，SMTP 465/SSL"},
	{ID: "seekli", Name: "Nodeseek 邮箱 (@seek.li)", Domains: []string{"seek.li"}, IMAPHost: "mail.seek.li", IMAPPort: 993, IMAPSSL: true, SMTPHost: "mail.seek.li", SMTPPort: 465, SMTPSSL: true, Note: "用户名=完整邮箱地址，密码=后台生成的“应用密码”；IMAP 993/SSL，SMTP 465/SSL"},
	{ID: "cf", Name: "Cloudflare 自建 / 自定义域名", Domains: []string{}, IMAPHost: "", IMAPPort: 993, IMAPSSL: true, SMTPHost: "", SMTPPort: 465, SMTPSSL: true, Note: "自建邮件服务器（域名托管于 Cloudflare）：默认按 mail.你的域名 自动填充，可手动改为 imap./smtp.；Cloudflare 仅提供 DNS/邮件路由(转发)，IMAP/SMTP 需你的邮件服务器提供"},
	{ID: "cftemp", Name: "Cloudflare Temp Email（HTTP API 收信）", Domains: []string{}, IMAPHost: "", IMAPPort: 0, IMAPSSL: false, SMTPHost: "", SMTPPort: 0, SMTPSSL: false, Note: "临时邮箱 HTTP API：填 API 地址与邮箱地址凭证，仅收信、不发信"},
	{ID: "custom", Name: "自定义 / 企业邮箱", Domains: []string{}, IMAPHost: "", IMAPPort: 993, IMAPSSL: true, SMTPHost: "", SMTPPort: 465, SMTPSSL: true, Note: "手工填写服务器地址与端口"},
}

// MatchPreset 根据邮箱域名匹配预设，未命中返回自定义模板。
func MatchPreset(email string) Preset {
	at := strings.LastIndex(email, "@")
	if at >= 0 {
		domain := strings.ToLower(email[at+1:])
		for _, p := range Presets {
			for _, d := range p.Domains {
				if domain == d {
					return p
				}
			}
		}
	}
	for _, p := range Presets {
		if p.ID == "custom" {
			return p
		}
	}
	return Presets[len(Presets)-1]
}

// CFHosts 根据邮箱域名派生 Cloudflare/自建邮件常见主机（mail.<domain>）。
func CFHosts(email string) (imap, smtp string) {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return "", ""
	}
	d := strings.ToLower(strings.TrimSpace(email[at+1:]))
	if d == "" {
		return "", ""
	}
	return "mail." + d, "mail." + d
}
