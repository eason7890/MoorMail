package mail

import (
	"strings"
	"testing"
)

func TestHTMLToTextStripsStyleAndScript(t *testing.T) {
	in := `<html><head><style>.a{color:red}</style></head><body><style>.x{display:none}</style><script>alert(1)</script><p>Hello <b>World</b></p></body></html>`
	out := HTMLToText(in)
	if strings.Contains(out, "color") || strings.Contains(out, "alert") || strings.Contains(out, ".x") {
		t.Fatalf("style/script leaked into text: %q", out)
	}
	if !strings.Contains(out, "Hello") || !strings.Contains(out, "World") {
		t.Fatalf("content lost: %q", out)
	}
}

func TestZipSlipSanitization(t *testing.T) {
	cases := []string{"../../evil.sh", `..\..\evil.sh`, "..%2f..%2fevil", "/etc/passwd", "a\x00b.txt", "....//x", "normal.pdf"}
	for _, c := range cases {
		got := SanitizeFilename(c)
		if strings.ContainsAny(got, "/\\") || strings.Contains(got, "..") {
			t.Errorf("SanitizeFilename(%q)=%q still dangerous", c, got)
		}
		if got == "" {
			t.Errorf("SanitizeFilename(%q) empty", c)
		}
	}
}

func TestStripCSSBlocksAndComments(t *testing.T) {
	in := "<head><style>body{margin:0}</style></head><!-- /* Google webfonts */ --><p>你好 Hello</p><script>x()</script>"
	out := HTMLToText(in)
	for _, bad := range []string{"margin", "Google webfonts", "x()", "body{"} {
		if strings.Contains(out, bad) {
			t.Errorf("摘要残留 %q: %q", bad, out)
		}
	}
	if !strings.Contains(out, "你好 Hello") {
		t.Errorf("正文丢失: %q", out)
	}
	if s := StripCSSBlocks("a<style>.x{color:red}</style>b<!--c-->d"); strings.Contains(s, "color") || strings.Contains(s, "c") {
		t.Errorf("StripCSSBlocks 残留: %q", s)
	}
}
