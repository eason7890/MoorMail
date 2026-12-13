package mail

import "testing"

func TestNewDialerSchemes(t *testing.T) {
	cases := []string{
		"",
		"direct",
		"socks5://127.0.0.1:1080",
		"127.0.0.1:1080",
		"socks5://user:pw@127.0.0.1:1080",
		"http://127.0.0.1:7890",
		"http://user:pw@proxy.local:8080",
	}
	for _, c := range cases {
		if _, err := NewDialer(c); err != nil {
			t.Errorf("NewDialer(%q) unexpected error: %v", c, err)
		}
	}
	if _, err := NewDialer("ftp://bad:1"); err == nil {
		t.Error("expected error for unsupported scheme")
	}
}

func TestResolveProxy(t *testing.T) {
	SetDefaultProxy("socks5://global:1080")
	defer SetDefaultProxy("")
	if resolveProxy("") != "socks5://global:1080" {
		t.Error("should fall back to global proxy")
	}
	if resolveProxy("direct") != "direct" {
		t.Error("account proxy should override global")
	}
}
