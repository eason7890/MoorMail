package notify

import (
	"strings"
	"testing"

	"moormail/internal/store"
)

func TestFallbackAnalyzeOTP(t *testing.T) {
	in := MailInput{From: "GitHub <noreply@github.com>", Subject: "登录验证", BodyText: "您好，您的验证码是 482913，5 分钟内有效。"}
	r := FallbackAnalyze(in)
	if r.Category != "otp" || r.Code != "482913" {
		t.Fatalf("otp got %+v", r)
	}
}

func TestFallbackAnalyzePromo(t *testing.T) {
	in := MailInput{From: "shop@example.com", Subject: "限时折扣", BodyText: "本周大促销，优惠券限时折扣，点击退订。"}
	r := FallbackAnalyze(in)
	if r.Category != "promo_spam" {
		t.Fatalf("promo got %+v", r)
	}
}

func TestFallbackAnalyzeNormal(t *testing.T) {
	in := MailInput{From: "boss@example.com", Subject: "周报", BodyText: string([]rune(strings.Repeat("项目", 200)))}
	r := FallbackAnalyze(in)
	if r.Category != "normal" {
		t.Fatalf("normal got %+v", r)
	}
	if len([]rune(r.Summary)) > 160 {
		t.Fatalf("summary too long: %d", len([]rune(r.Summary)))
	}
}

func TestParseAnalysisJSONCodeFence(t *testing.T) {
	content := "```json\n{\"category\":\"Otp\",\"code\":\"123456\",\"service\":\"X\",\"summary\":\"验证码\",\"action_items\":[\"登录\"]}\n```"
	r, err := ParseAnalysisJSON(content)
	if err != nil {
		t.Fatal(err)
	}
	if r.Category != "otp" || r.Code != "123456" || len(r.ActionItems) != 1 {
		t.Fatalf("parsed %+v", r)
	}
}

func TestPreprocessRuneTruncate(t *testing.T) {
	cfg := store.NotifyConfig{AIMaxChars: 1000}
	in := MailInput{BodyText: strings.Repeat("中", 3000)}
	out := Preprocess(cfg, in)
	if n := len([]rune(out)); n != 1000 {
		t.Fatalf("rune len=%d want 1000", n)
	}
}
