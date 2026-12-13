package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"moormail/internal/config"
	"moormail/internal/store"
)

func TestBasePathCSRF(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &config.Config{DataDir: dir, Secret: "k", BasePath: "/mail", PageSize: 50, SyncInterval: 3600}
	srv := New(cfg, st)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/mail/api/contacts", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site POST under BASE_PATH should be 403, got %d", resp.StatusCode)
	}
}
