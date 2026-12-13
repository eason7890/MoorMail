package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	xproxy "golang.org/x/net/proxy"
)

// Dialer 同时提供 Dial 与 DialContext，兼容 go-imap(client.Dialer) 与 go-mail(DialContextFunc)。
type Dialer interface {
	Dial(network, addr string) (net.Conn, error)
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// defaultProxy 是全局出站代理，空表示直连。用 atomic.Value 保证并发读写安全。
var defaultProxy atomic.Value // string

// SetDefaultProxy 设置全局默认代理（来自环境变量 OUTBOUND_PROXY）。
func SetDefaultProxy(p string) { defaultProxy.Store(strings.TrimSpace(p)) }

// CurrentProxy 返回当前运行时全局出站代理（供通知/AI 模块复用）。
func CurrentProxy() string { return getDefaultProxy() }

func getDefaultProxy() string {
	if v, ok := defaultProxy.Load().(string); ok {
		return v
	}
	return ""
}

// resolveProxy 账号级代理优先，其次全局，空为直连。
func resolveProxy(accountProxy string) string {
	if strings.TrimSpace(accountProxy) != "" {
		return strings.TrimSpace(accountProxy)
	}
	return getDefaultProxy()
}

type directDialer struct{}

// allowPrivateSet/allowPrivateVal 允许前端设置中心在运行期显式开关内网邮件服务器放行，
// 未设置时回退到环境变量 ALLOW_PRIVATE_MAIL_HOST。
var (
	allowPrivateSet atomic.Bool
	allowPrivateVal atomic.Bool
)

// SetAllowPrivateMailHost 运行期设置是否放行内网/回环邮件服务器（覆盖环境变量）。
func SetAllowPrivateMailHost(b bool) {
	allowPrivateVal.Store(b)
	allowPrivateSet.Store(true)
}

// allowPrivateMailHost 允许显式放行局域网自建邮局。
func allowPrivateMailHost() bool {
	if allowPrivateSet.Load() {
		return allowPrivateVal.Load()
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv("ALLOW_PRIVATE_MAIL_HOST")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// isBlockedDialIP 判断解析出的真实 IP 是否属于内网/回环/链路本地/未指定等需拦截范围。
func isBlockedDialIP(host string) bool {
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return true // 无法解析为 IP 时按可疑处理，防止 DNS Rebinding 绕过
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// safeControl 是 net.Dialer.Control 钩子：连接建立前校验已解析的真实 IP，阻断 SSRF。
func safeControl(network, address string, c syscall.RawConn) error {
	if allowPrivateMailHost() {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if isBlockedDialIP(host) {
		return fmt.Errorf("SSRF 拦截：拒绝连接内网地址 %s", host)
	}
	return nil
}

// checkDialTarget 校验代理隧道要连接的目标地址，防止经代理通道发起 SSRF。
// IP 字面量直接判断；域名先解析，任一解析结果落在私有/回环/链路本地/未指定网段即拒绝。
func checkDialTarget(addr string) error {
	if allowPrivateMailHost() {
		return nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return fmt.Errorf("SSRF 拦截：目标地址为空")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedDialIP(host) {
			return fmt.Errorf("SSRF 拦截：拒绝隧道连接内网地址 %s", host)
		}
		return nil
	}
	ips, lerr := net.DefaultResolver.LookupIPAddr(context.Background(), host)
	if lerr != nil {
		return fmt.Errorf("SSRF 拦截：无法解析目标主机 %s: %w", host, lerr)
	}
	for _, ipa := range ips {
		if isBlockedDialIP(ipa.IP.String()) {
			return fmt.Errorf("SSRF 拦截：目标主机 %s 解析到内网地址 %s", host, ipa.IP.String())
		}
	}
	return nil
}

func (directDialer) Dial(n, a string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 20 * time.Second, Control: safeControl}
	return d.Dial(n, a)
}
func (directDialer) DialContext(ctx context.Context, n, a string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 20 * time.Second, Control: safeControl}
	return d.DialContext(ctx, n, a)
}

// NewDialer 根据代理地址构造 Dialer。支持：
//
//	空 / direct / none       直连
//	socks5://[user:pass@]h:p SOCKS5（也可直接写 h:p，默认按 socks5）
//	http://[user:pass@]h:p    HTTP CONNECT 代理
func NewDialer(proxyURL string) (Dialer, error) {
	p := strings.TrimSpace(proxyURL)
	if p == "" || strings.EqualFold(p, "direct") || strings.EqualFold(p, "none") {
		return directDialer{}, nil
	}
	if !strings.Contains(p, "://") {
		p = "socks5://" + p
	}
	u, err := url.Parse(p)
	if err != nil {
		return nil, fmt.Errorf("代理地址无效: %w", err)
	}
	base := &net.Dialer{Timeout: 20 * time.Second}

	switch strings.ToLower(u.Scheme) {
	case "socks5", "socks5h":
		var auth *xproxy.Auth
		if u.User != nil {
			auth = &xproxy.Auth{User: u.User.Username()}
			if pw, ok := u.User.Password(); ok {
				auth.Password = pw
			}
		}
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "1080")
		}
		d, err := xproxy.SOCKS5("tcp", host, auth, base)
		if err != nil {
			return nil, err
		}
		return &socksDialer{d: d}, nil
	case "http", "https":
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "8080")
		}
		return &httpProxyDialer{proxyHost: host, user: u.User, base: base, tls: strings.EqualFold(u.Scheme, "https")}, nil
	default:
		return nil, fmt.Errorf("不支持的代理协议: %s", u.Scheme)
	}
}

type socksDialer struct{ d xproxy.Dialer }

func (s *socksDialer) Dial(n, a string) (net.Conn, error) {
	if err := checkDialTarget(a); err != nil {
		return nil, err
	}
	return s.d.Dial(n, a)
}
func (s *socksDialer) DialContext(ctx context.Context, n, a string) (net.Conn, error) {
	if err := checkDialTarget(a); err != nil {
		return nil, err
	}
	if cd, ok := s.d.(xproxy.ContextDialer); ok {
		return cd.DialContext(ctx, n, a)
	}
	return s.d.Dial(n, a)
}

type httpProxyDialer struct {
	proxyHost string
	user      *url.Userinfo
	base      *net.Dialer
	tls       bool
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func (h *httpProxyDialer) Dial(n, a string) (net.Conn, error) {
	return h.DialContext(context.Background(), n, a)
}

func (h *httpProxyDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if err := checkDialTarget(addr); err != nil {
		return nil, err
	}
	raw, err := h.base.DialContext(ctx, "tcp", h.proxyHost)
	if err != nil {
		return nil, err
	}
	var conn net.Conn = raw
	if h.tls {
		phost := h.proxyHost
		if hn, _, e := net.SplitHostPort(h.proxyHost); e == nil {
			phost = hn
		}
		tc := tls.Client(raw, &tls.Config{ServerName: phost})
		if e := tc.HandshakeContext(ctx); e != nil {
			raw.Close()
			return nil, e
		}
		conn = tc
	}
	var sb strings.Builder
	sb.WriteString("CONNECT " + addr + " HTTP/1.1\r\n")
	sb.WriteString("Host: " + addr + "\r\n")
	if h.user != nil {
		u := h.user.Username()
		pw, _ := h.user.Password()
		auth := base64.StdEncoding.EncodeToString([]byte(u + ":" + pw))
		sb.WriteString("Proxy-Authorization: Basic " + auth + "\r\n")
	}
	sb.WriteString("\r\n")
	if _, err := conn.Write([]byte(sb.String())); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: "CONNECT"})
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, fmt.Errorf("代理 CONNECT 失败: %s", resp.Status)
	}
	// 返回包装了 bufio.Reader 的连接，防止 ReadResponse 预读的字节丢失
	return &bufferedConn{Conn: conn, r: br}, nil
}

// newHTTPClient 返回按全局代理配置出站的 HTTP 客户端（用于 OAuth 等 HTTPS 请求）。
func newHTTPClient() *http.Client {
	tr := &http.Transport{}
	if p := strings.TrimSpace(getDefaultProxy()); p != "" && !strings.EqualFold(p, "direct") && !strings.EqualFold(p, "none") {
		if d, err := NewDialer(p); err == nil {
			tr.DialContext = d.DialContext
		}
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: tr}
}
