package mail

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSanitizeHTMLStyleAllowlist(t *testing.T) {
	in := `<div style="color:#000;font-size:14px;background-image:url(http://evil/t.png);position:fixed;z-index:9999">hi</div>`
	out := SanitizeHTML(in)
	low := strings.ToLower(out)
	if strings.Contains(low, "background-image") {
		t.Errorf("background-image 未被移除: %s", out)
	}
	if strings.Contains(low, "position") {
		t.Errorf("position 未被移除: %s", out)
	}
	if strings.Contains(low, "z-index") {
		t.Errorf("z-index 未被移除: %s", out)
	}
	if !strings.Contains(low, "color") || !strings.Contains(low, "font-size") {
		t.Errorf("安全排版样式被误删: %s", out)
	}
	// expression 属非法/危险 CSS，整体应被剥离且不得残留
	if o2 := SanitizeHTML(`<p style="expression(alert(1));color:red">x</p>`); strings.Contains(strings.ToLower(o2), "expression") {
		t.Errorf("expression 未被移除: %s", o2)
	}
}

func TestSSRFPrivateBlocked(t *testing.T) {
	os.Unsetenv("ALLOW_PRIVATE_MAIL_HOST")
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "192.168.0.1", "169.254.1.1", "::1", "0.0.0.0"} {
		if !isBlockedDialIP(ip) {
			t.Errorf("内网地址 %s 应被拦截", ip)
		}
	}
	if isBlockedDialIP("8.8.8.8") {
		t.Error("公网地址 8.8.8.8 不应被拦截")
	}
	if err := safeControl("tcp", "127.0.0.1:25", nil); err == nil {
		t.Error("默认应拒绝连接内网 SMTP")
	}
	os.Setenv("ALLOW_PRIVATE_MAIL_HOST", "true")
	defer os.Unsetenv("ALLOW_PRIVATE_MAIL_HOST")
	if err := safeControl("tcp", "127.0.0.1:25", nil); err != nil {
		t.Errorf("显式放行后应允许: %v", err)
	}
}

// TestProxyDialersBlockPrivateTarget 验证经 SOCKS5 / HTTP CONNECT 代理拨号前，
// 对目标地址执行 SSRF 校验，拒绝内网/回环目标（如 127.0.0.1:6379）。
func TestProxyDialersBlockPrivateTarget(t *testing.T) {
	os.Unsetenv("ALLOW_PRIVATE_MAIL_HOST")

	h := &httpProxyDialer{proxyHost: "127.0.0.1:1080", base: &net.Dialer{Timeout: 2 * time.Second}}
	if _, err := h.DialContext(context.Background(), "tcp", "127.0.0.1:6379"); err == nil {
		t.Fatal("httpProxyDialer.DialContext 应拒绝内网目标 127.0.0.1:6379")
	}
	if _, err := h.Dial("tcp", "127.0.0.1:6379"); err == nil {
		t.Fatal("httpProxyDialer.Dial 应拒绝内网目标 127.0.0.1:6379")
	}

	sd := &socksDialer{d: directDialer{}}
	if _, err := sd.DialContext(context.Background(), "tcp", "127.0.0.1:6379"); err == nil {
		t.Fatal("socksDialer.DialContext 应拒绝内网目标 127.0.0.1:6379")
	}
	if _, err := sd.Dial("tcp", "127.0.0.1:6379"); err == nil {
		t.Fatal("socksDialer.Dial 应拒绝内网目标 127.0.0.1:6379")
	}

	// 域名解析到回环同样应拒绝
	if _, err := h.DialContext(context.Background(), "tcp", "localhost:6379"); err == nil {
		t.Fatal("目标域名解析到回环地址时应拒绝")
	}
}
