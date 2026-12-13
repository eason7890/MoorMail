package store

import (
	"strings"
	"testing"
)

func TestMarkMessageNotifiedIdempotent(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 1, Subject: "x", Date: 1})
	if err != nil || id == 0 {
		t.Fatalf("insert: %v", err)
	}
	ok, err := st.MarkMessageNotified(id)
	if err != nil || !ok {
		t.Fatalf("first mark ok=%v err=%v", ok, err)
	}
	ok2, err := st.MarkMessageNotified(id)
	if err != nil || ok2 {
		t.Fatalf("second mark should be false, ok=%v err=%v", ok2, err)
	}
}

func TestNotifyConfigMaskAndEncrypt(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	secret := "sk-abcdef1234567890"
	cfg := NotifyConfig{AIEnabled: true, AIAPIKey: secret, NotifyEnabled: true, TGBotToken: "123456:ABCDEF-x", NormalMode: "summary", OTPMode: "code_only", PromoMode: "none"}
	if err := st.SaveNotifyConfig(cfg); err != nil {
		t.Fatal(err)
	}
	// 落库应为密文（非明文）
	raw, _ := st.kvGet("notify.ai_api_key")
	if raw == secret || strings.Contains(raw, "sk-abcdef") {
		t.Fatalf("api key stored in plaintext: %q", raw)
	}
	got, _ := st.GetNotifyConfig()
	if got.AIAPIKey != secret {
		t.Fatalf("decrypt mismatch: %q", got.AIAPIKey)
	}
	masked, _ := st.GetNotifyConfigMasked()
	if masked.AIAPIKey == secret || masked.AIAPIKey != MaskSecret(secret) {
		t.Fatalf("mask mismatch: %q", masked.AIAPIKey)
	}
	// 回传掩码保存不应覆盖原密文
	put := masked
	put.NormalMode = "full"
	if err := st.SaveNotifyConfig(put); err != nil {
		t.Fatal(err)
	}
	got2, _ := st.GetNotifyConfig()
	if got2.AIAPIKey != secret {
		t.Fatalf("mask save overwrote secret: %q", got2.AIAPIKey)
	}
	if got2.NormalMode != "full" {
		t.Fatalf("normal mode not saved: %q", got2.NormalMode)
	}
}
