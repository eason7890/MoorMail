package store

import "testing"

func TestTrashMessageClearsUnread(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f, _ := st.UpsertFolder(&Folder{AccountID: 2, Name: "INBOX", Path: "INBOX"})
	tr, _ := st.UpsertFolder(&Folder{AccountID: 2, Name: "已删除", Path: "已删除"})
	id, _ := st.InsertMessage(&Message{AccountID: 2, FolderID: f, UID: 1, Subject: "u", Seen: false, Date: 1})
	st.RecomputeUnread(f)
	if ff, _ := st.GetFolder(f); ff.Unread != 1 {
		t.Fatalf("setup unread=%d want 1", ff.Unread)
	}
	if err := st.TrashMessage(id); err != nil {
		t.Fatal(err)
	}
	if ff, _ := st.GetFolder(f); ff.Unread != 0 {
		t.Fatalf("source unread=%d want 0", ff.Unread)
	}
	if ft, _ := st.GetFolder(tr); ft.Unread != 0 {
		t.Fatalf("trash unread=%d want 0 (should be seen)", ft.Unread)
	}
	m, _ := st.GetMessage(id)
	if m == nil || m.FolderID != tr || !m.Seen {
		t.Fatalf("message not moved/seen: %+v", m)
	}
}

func TestSearchMixedShortWord(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 1, Subject: "Single only", BodyText: "Single only content", Date: 1})
	st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 2, Subject: "Single ZZ", BodyText: "contains ZZ here", Date: 2})
	_, total, err := st.ListMessages(MessageFilter{Search: "Single ZZ"})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("search 'Single ZZ' matched %d, want 1 (must require ZZ)", total)
	}
}
