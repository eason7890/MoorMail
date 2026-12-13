package mail

import "testing"

func TestPresetNodeseekAndCF(t *testing.T) {
	p := MatchPreset("a@nodeseek.org")
	if p.ID != "nodeseek" || p.IMAPHost != "mail.nodeseek.org" || p.SMTPHost != "mail.nodeseek.org" {
		t.Fatalf("nodeseek preset wrong: %+v", p)
	}
	ps := MatchPreset("b@seek.li")
	if ps.ID != "seekli" || ps.IMAPHost != "mail.seek.li" || ps.SMTPHost != "mail.seek.li" {
		t.Fatalf("seek.li preset wrong: %+v", ps)
	}
	imap, smtp := CFHosts("me@example.com")
	if imap != "mail.example.com" || smtp != "mail.example.com" {
		t.Fatalf("CFHosts wrong: %q %q", imap, smtp)
	}
	// cf preset 存在
	found := false
	for _, pr := range Presets {
		if pr.ID == "cf" {
			found = true
		}
	}
	if !found {
		t.Fatal("cf preset missing")
	}
}
