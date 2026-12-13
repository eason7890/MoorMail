package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"moormail/internal/config"
	"moormail/internal/store"
)

func newTestServer(t *testing.T, srv *Server) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func loginCookies(t *testing.T, base, user, pass string) []*http.Cookie {
	t.Helper()
	resp := postJSONWithCookies(t, base+"/api/login", map[string]any{"username": user, "pass": pass}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("login status=%d", resp.StatusCode)
	}
	c := resp.Cookies()
	resp.Body.Close()
	return c
}

func getJSON(t *testing.T, url string, cookies []*http.Cookie, v any) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s status=%d", url, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsPersistAndApply(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("testpass123"), bcrypt.MinCost)
	if err := st.EnsureAdmin("admin", string(hash)); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: dir, Secret: "k", PageSize: 50, SyncInterval: 3600, BackupKeep: 7, TranslateProvider: "google"}
	srv := New(cfg, st)
	ts := newTestServer(t, srv)

	cookies := loginCookies(t, ts.URL, "admin", "testpass123")

	// 默认应读到 .env 的 google
	var got settingsDTO
	getJSON(t, ts.URL+"/api/settings", cookies, &got)
	if got.TranslateProvider != "google" || got.PageSize != 50 {
		t.Fatalf("defaults unexpected: %+v", got)
	}

	// 保存自定义代理与翻译引擎
	body := map[string]any{
		"proxy":                "socks5://127.0.0.1:1080",
		"translateProvider":    "libre",
		"translateUrl":         "http://127.0.0.1:5000",
		"translateKey":         "secret-key-xyz",
		"translateProxy":       "",
		"allowPrivateMailHost": true,
		"syncInterval":         120,
		"fetchLimit":           100,
		"pageSize":             80,
		"backupKeep":           5,
	}
	resp := postJSONWithCookies(t, ts.URL+"/api/settings", body, cookies)
	if resp.StatusCode != 200 {
		t.Fatalf("save settings status=%d", resp.StatusCode)
	}
	resp.Body.Close()

	cs := srv.currentSettings()
	if cs.Proxy != "socks5://127.0.0.1:1080" || cs.TranslateProvider != "libre" || cs.PageSize != 80 || cs.SyncInterval != 120 {
		t.Fatalf("runtime settings not applied: %+v", cs)
	}
	// key 应加密存储但可解密回原文
	m, _ := st.GetSettings()
	if m["translate_key"] == "secret-key-xyz" || m["translate_key"] == "" {
		t.Fatalf("translate key should be encrypted at rest, got %q", m["translate_key"])
	}
	if st.Cipher.DecryptOrRaw(m["translate_key"]) != "secret-key-xyz" {
		t.Fatalf("translate key decrypt mismatch")
	}

	// 新建 Server 应能从数据库加载出同样的配置（重启不丢）
	srv2 := New(cfg, st)
	cs2 := srv2.currentSettings()
	if cs2.Proxy != cs.Proxy || cs2.TranslateProvider != "libre" || cs2.PageSize != 80 || !cs2.AllowPrivateMailHost {
		t.Fatalf("persisted settings not reloaded: %+v", cs2)
	}
}
