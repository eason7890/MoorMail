package mail

import (
	"strings"
	"testing"
)

func TestSplitMboxFirstMessageHeaders(t *testing.T) {
	mbox := "From MAILER-DAEMON Thu Jan  1 00:00:00 1970\n" +
		"From: Alice <a@x.com>\nSubject: First\n\nbody1\n\n" +
		"From MAILER-DAEMON Thu Jan  1 00:00:00 1970\n" +
		"From: Bob <b@x.com>\nSubject: Second\n\nbody2\n"
	parts := SplitMbox([]byte(mbox))
	if len(parts) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(parts))
	}
	m1 := parseHeader(parts[0])
	if m1.Subject != "First" || m1.FromAddr != "a@x.com" {
		t.Fatalf("first message header wrong: subj=%q from=%q", m1.Subject, m1.FromAddr)
	}
	m2 := parseHeader(parts[1])
	if m2.Subject != "Second" {
		t.Fatalf("second message header wrong: %q", m2.Subject)
	}
}

func TestStreamMboxNoFalseSplit(t *testing.T) {
	in := "From MAILER-DAEMON Thu Jan  1 00:00:00 1970\n" +
		"From: a@x.com\nSubject: S\n\nHello\nFrom the desk of Alice\nmore body\n"
	var parts [][]byte
	if err := StreamMbox(strings.NewReader(in), func(b []byte) error {
		cp := append([]byte(nil), b...)
		parts = append(parts, cp)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 {
		t.Fatalf("expected 1 message (From in body must not split), got %d", len(parts))
	}
	if !strings.Contains(string(parts[0]), "From the desk of Alice") {
		t.Fatalf("body line lost")
	}
}
