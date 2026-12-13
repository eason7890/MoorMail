package mail

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestGBKHeaderAndBodyDecoding(t *testing.T) {
	// "测试" 的 GBK 字节
	gbk := []byte{0xb2, 0xe2, 0xca, 0xd4}
	enc := base64.StdEncoding.EncodeToString(gbk)
	hdr := "=?GBK?B?" + enc + "?="
	if got := decodeHeader(hdr); got != "测试" {
		t.Fatalf("decodeHeader gbk = %q, want 测试", got)
	}
	raw := "From: a@x.com\r\nSubject: t\r\nContent-Type: text/plain; charset=gbk\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" + string(gbk)
	text, _, _ := parseBody(strings.NewReader(raw))
	if !strings.Contains(text, "测试") {
		t.Fatalf("parseBody gbk body = %q, want contains 测试", text)
	}
}
