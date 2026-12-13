package store

import (
	"testing"
	"time"
)

func TestReindexFTSIfEmptyNoDeadlock(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.InsertMessage(&Message{AccountID: 1, FolderID: 10, UID: 1, Subject: "Hello", BodyText: "hello world body", Date: 1})
	if err != nil || id == 0 {
		t.Fatalf("insert: %v %d", err, id)
	}
	_ = st.SetNote(id, "important note")
	if _, err := st.db.Exec(`DELETE FROM mail_fts`); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { st.ReindexFTSIfEmpty(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ReindexFTSIfEmpty deadlocked")
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM mail_fts`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("fts not rebuilt: %d %v", n, err)
	}
}

func TestTrashAndMoveMessageUIDCollision(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f1, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "INBOX", Path: "INBOX"})
	f2, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "Archive", Path: "Archive"})
	trash, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "已删除", Path: "已删除"})

	// 两个文件夹都存在 uid=1 的邮件，制造 UNIQUE 冲突隐患
	id1, e1 := st.InsertMessage(&Message{AccountID: 1, FolderID: f1, UID: 1, Subject: "a", Seen: false, Date: 1})
	id2, e2 := st.InsertMessage(&Message{AccountID: 1, FolderID: f2, UID: 1, Subject: "b", Seen: false, Date: 2})
	if e1 != nil || e2 != nil || id1 == 0 || id2 == 0 {
		t.Fatalf("insert msgs: %v %v %d %d", e1, e2, id1, id2)
	}
	t.Logf("folders f1=%d f2=%d trash=%d msgs id1=%d id2=%d", f1, f2, trash, id1, id2)

	if err := st.MoveMessage(id1, f2); err != nil {
		t.Fatalf("move into folder with same uid failed: %v", err)
	}
	m1, _ := st.GetMessage(id1)
	if m1.FolderID != f2 {
		t.Fatalf("folder not changed")
	}
	if m1.UID == 1 || m1.UID < 1000000000 {
		t.Fatalf("uid should be reassigned to high non-conflicting value, got %d", m1.UID)
	}
	if f, _ := st.GetFolder(f1); f.Unread != 0 {
		t.Fatalf("source unread should be 0, got %d", f.Unread)
	}
	if f, _ := st.GetFolder(f2); f.Unread != 2 {
		t.Fatalf("target unread should be 2 (id1+id2), got %d", f.Unread)
	}

	if err := st.TrashMessage(id2); err != nil {
		t.Fatalf("trash failed: %v", err)
	}
	m2, e3 := st.GetMessage(id2)
	if e3 != nil || m2 == nil {
		t.Fatalf("get msg2 after trash: %v (trash=%d)", e3, trash)
	}
	if m2.FolderID != trash {
		t.Fatalf("not moved to trash")
	}
	if m2.UID < 1000000000 {
		t.Fatalf("trash uid should be high non-conflicting value, got %d", m2.UID)
	}
	if f, _ := st.GetFolder(f2); f.Unread != 1 {
		t.Fatalf("after trashing id2, f2 unread should be 1 (id1 remains), got %d", f.Unread)
	}
}

func TestFTSMultiWordAndShortPunctuation(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 1, Subject: "Style and Hello world", BodyText: "Style and Hello world content", Date: 1})
	st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 2, Subject: "He is here", BodyText: "He is here now", Date: 2})

	msgs, total, err := st.ListMessages(MessageFilter{Search: "Style Hello"})
	if err != nil || total < 1 {
		t.Fatalf("multiword search failed: total=%d err=%v", total, err)
	}
	_ = msgs

	_, total2, err := st.ListMessages(MessageFilter{Search: "He--"})
	if err != nil || total2 < 1 {
		t.Fatalf("short-punctuation search failed: total=%d err=%v", total2, err)
	}
}
