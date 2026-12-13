package store

import "testing"

func TestDedupeMessagesAcrossFolders(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f1, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "INBOX", Path: "INBOX"})
	f2, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "所有邮件", Path: "所有邮件"})
	mid := "<dup@google.com>"
	id1, _ := st.InsertMessage(&Message{AccountID: 1, FolderID: f1, UID: 1, MessageID: mid, Subject: "x", Date: 10})
	id2, _ := st.InsertMessage(&Message{AccountID: 1, FolderID: f2, UID: 2, MessageID: mid, Subject: "x", Date: 10})
	if id1 == 0 || id2 == 0 {
		t.Fatalf("setup insert failed: %d %d", id1, id2)
	}
	var n int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE account_id=1`).Scan(&n)
	if n != 2 {
		t.Fatalf("setup want 2 rows, got %d", n)
	}
	removed, err := st.DedupeMessages()
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed=%d want 1", removed)
	}
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE account_id=1`).Scan(&n)
	if n != 1 {
		t.Fatalf("after dedupe want 1 row, got %d", n)
	}
	// 保留最小 id（INBOX 副本）
	var kept int64
	_ = st.db.QueryRow(`SELECT id FROM messages WHERE account_id=1`).Scan(&kept)
	if kept != id1 {
		t.Fatalf("kept id=%d want %d", kept, id1)
	}
}
