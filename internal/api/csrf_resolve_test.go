package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"moormail/internal/config"
	"moormail/internal/store"
)

func TestCSRFRequiresXRequestedWith(t *testing.T) {
	h := csrfProtect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	cases := []struct {
		name    string
		method  string
		path    string
		headers map[string]string
		want    int
	}{
		{"GET 免校验", "GET", "/api/messages", nil, http.StatusOK},
		{"POST 缺少自定义头被拒", "POST", "/api/contacts", nil, http.StatusForbidden},
		{"POST 空 Origin 有自定义头放行", "POST", "/api/contacts", map[string]string{"X-Requested-With": "MoorMail"}, http.StatusOK},
		{"POST 跨站 Origin 拒绝", "POST", "/api/contacts", map[string]string{"X-Requested-With": "MoorMail", "Origin": "https://evil.com"}, http.StatusForbidden},
		{"POST 同源 Origin 放行", "POST", "/api/contacts", map[string]string{"X-Requested-With": "MoorMail", "Origin": "http://example.com"}, http.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, "http://example.com"+c.path, strings.NewReader("{}"))
			req.Host = "example.com"
			for k, v := range c.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("%s: got %d want %d", c.name, rec.Code, c.want)
			}
		})
	}
}

func TestResolvePathTraversal(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &config.Config{DataDir: dir, Secret: "k"}
	srv := New(cfg, st)

	bad := []string{"", "../etc/passwd", "../../x", "a/../../b", "/etc/passwd", "/abs"}
	for _, p := range bad {
		if _, err := srv.resolvePath(p); err == nil {
			t.Errorf("resolvePath(%q) 应拒绝", p)
		}
	}
	good := []string{"attach/ab/cd", "eml/1/2/3.eml"}
	for _, p := range good {
		if _, err := srv.resolvePath(p); err != nil {
			t.Errorf("resolvePath(%q) 不应报错: %v", p, err)
		}
	}
}
