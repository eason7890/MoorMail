package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"moormail/internal/config"
	"moormail/internal/store"
)

func postJSONWithCookies(t *testing.T, url string, body any, cookies []*http.Cookie) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "MoorMail")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestChangePasswordInvalidatesSessions(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("oldpass"), bcrypt.MinCost)
	if err := st.EnsureAdmin("admin", string(hash)); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: dir, Secret: "k", PageSize: 50, SyncInterval: 3600, AdminUser: "admin"}
	srv := New(cfg, st)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := postJSONWithCookies(t, ts.URL+"/api/login", map[string]any{"username": "admin", "pass": "oldpass"}, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("login failed: %d", resp.StatusCode)
	}
	oldCookies := resp.Cookies()
	resp.Body.Close()

	resp2 := postJSONWithCookies(t, ts.URL+"/api/change-pass", map[string]any{"old": "oldpass", "new": "newpass1"}, oldCookies)
	if resp2.StatusCode != 200 {
		t.Fatalf("change-pass failed: %d", resp2.StatusCode)
	}
	resp2.Body.Close()

	// 用旧 cookie 访问应 401
	req, _ := http.NewRequest("GET", ts.URL+"/api/me", nil)
	for _, c := range oldCookies {
		req.AddCookie(c)
	}
	r3, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Body.Close()
	if r3.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old session should be invalidated, got %d", r3.StatusCode)
	}
}
