package mail

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"moormail/internal/store"
)

func TestSyncCFTempDedupe(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	accID, err := st.CreateAccount(&store.Account{UserID: 1, Name: "cf", Email: "u@example.com", AuthType: "cf_temp", IMAPHost: "http://placeholder"}, "tok")
	if err != nil {
		t.Fatal(err)
	}
	raw := "From: Alice <a@b.com>\r\nTo: u@example.com\r\nSubject: Hello\r\nMessage-ID: <m1@b>\r\nDate: Mon, 01 Jan 2026 10:00:00 +0800\r\n\r\nbody text"
	payload := map[string]any{"results": []map[string]any{{"id": "1", "message_id": "<m1@b>", "raw": raw}}, "count": 1}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer srv.Close()
	acc, _ := st.GetAccount(accID)
	acc.IMAPHost = srv.URL
	if err := TestCFTempAPI(acc, "tok"); err != nil {
		t.Fatalf("test api: %v", err)
	}
	res, err := SyncCFTemp(acc, "tok", st, SyncOptions{})
	if err != nil || res.Messages != 1 {
		t.Fatalf("first sync res=%+v err=%v", res, err)
	}
	if !st.MessageExistsByMessageID(accID, "<m1@b>") {
		t.Fatal("message not stored")
	}
	res2, err := SyncCFTemp(acc, "tok", st, SyncOptions{})
	if err != nil || res2.Messages != 0 {
		t.Fatalf("second sync should dedupe, res=%+v err=%v", res2, err)
	}
}
