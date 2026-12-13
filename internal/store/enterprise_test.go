package store

import (
	"strconv"
	"testing"
)

func TestEnsureContactAutoDedup(t *testing.T) {
	dir := t.TempDir()
	st, _ := Open(dir+"/x.db", "k")
	defer st.Close()
	ok, _ := st.EnsureContactAuto("Alice", "alice@example.com")
	if !ok {
		t.Fatal("first insert should create")
	}
	ok, _ = st.EnsureContactAuto("Alice2", "ALICE@example.com")
	if ok {
		t.Fatal("duplicate email should not insert")
	}
	list, _ := st.ListContacts()
	if len(list) != 1 {
		t.Fatalf("contacts=%d", len(list))
	}
}

func TestBatchMessages(t *testing.T) {
	dir := t.TempDir()
	st, _ := Open(dir+"/x.db", "k")
	defer st.Close()
	inbox, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "INBOX", Path: "INBOX", Special: "inbox"})
	trash, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "已删除", Path: "Trash", Special: "trash"})
	var ids []int64
	for i := 0; i < 3; i++ {
		id, err := st.InsertMessage(&Message{AccountID: 1, FolderID: inbox, UID: uint32(i + 1), Subject: "m", Date: int64(i + 1), CreatedAt: int64(i + 1), Seen: false})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	st.RecomputeUnread(inbox)
	if f, _ := st.GetFolder(inbox); f.Unread != 3 {
		t.Fatalf("setup unread=%d", f.Unread)
	}
	if n, err := st.BatchMessages(ids, "read", ""); err != nil || n != 3 {
		t.Fatalf("read batch n=%d err=%v", n, err)
	}
	if f, _ := st.GetFolder(inbox); f.Unread != 0 {
		t.Fatalf("after read unread=%d", f.Unread)
	}
	if _, err := st.BatchMessages(ids[:2], "star", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.BatchMessages(ids[:1], "label", "重要"); err != nil {
		t.Fatal(err)
	}
	m, _ := st.GetMessage(ids[0])
	if !m.Starred || m.Labels != "重要" {
		t.Fatalf("star/label failed: %+v", m)
	}
	if _, err := st.BatchMessages(ids[:1], "move", strconv.FormatInt(trash, 10)); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMessage(ids[0]); m.FolderID != trash {
		t.Fatalf("move failed folder=%d", m.FolderID)
	}
	if _, err := st.BatchMessages(ids[1:2], "delete", ""); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMessage(ids[1]); m.FolderID != trash {
		t.Fatalf("delete should move to trash, folder=%d", m.FolderID)
	}
}
