package mail

import (
	"bytes"
	"io"
	"testing"
)

// TestAppendLiteralReadsToEOF 验证 append_sent 使用的 imap.Literal 能正确推进游标并读到 io.EOF，
// 而不会像原手写值接收者实现那样反复返回同一段数据导致 c.Append 死循环。
func TestAppendLiteralReadsToEOF(t *testing.T) {
	raw := []byte("Subject: hi\r\n\r\nbody of message")
	l := newAppendLiteral(raw)
	if l.Len() != len(raw) {
		t.Fatalf("Len()=%d want %d", l.Len(), len(raw))
	}
	got, err := io.ReadAll(l)
	if err != nil {
		t.Fatalf("ReadAll err: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("读到的内容不一致: %q", got)
	}
}

// TestAppendLiteralExplicitEOF 分小块读取，显式断言最终返回 io.EOF。
func TestAppendLiteralExplicitEOF(t *testing.T) {
	l := newAppendLiteral([]byte("abc"))
	buf := make([]byte, 2)
	if n, err := l.Read(buf); err != nil || string(buf[:n]) != "ab" {
		t.Fatalf("first read: n=%d err=%v", n, err)
	}
	if n, err := l.Read(buf); err != nil || string(buf[:n]) != "c" {
		t.Fatalf("second read: n=%d err=%v", n, err)
	}
	n, err := l.Read(buf)
	if n != 0 || err != io.EOF {
		t.Fatalf("expected EOF, got n=%d err=%v", n, err)
	}
}
