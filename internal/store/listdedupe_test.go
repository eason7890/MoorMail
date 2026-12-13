package store

import "testing"

func TestListMessagesAggregateDedupe(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f1, _ := st.UpsertFolder(&Folder{AccountID: 9, Name: "INBOX", Path: "INBOX"})
	f2, _ := st.UpsertFolder(&Folder{AccountID: 9, Name: "所有邮件", Path: "所有邮件"})
	mid := "<same@gmail.com>"
	_, _ = st.InsertMessage(&Message{AccountID: 9, FolderID: f1, UID: 1, MessageID: mid, Subject: "dup", Date: 100})
	_, _ = st.InsertMessage(&Message{AccountID: 9, FolderID: f2, UID: 2, MessageID: mid, Subject: "dup", Date: 100})

	// 聚合视图（无 folder）应去重为 1
	msgs, total, err := st.ListMessages(MessageFilter{AccountID: 9, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(msgs) != 1 {
		t.Fatalf("aggregate dedupe: total=%d len=%d want 1", total, len(msgs))
	}
	// 指定 folder 时各自仍可见
	_, t1, _ := st.ListMessages(MessageFilter{AccountID: 9, FolderID: f1})
	_, t2, _ := st.ListMessages(MessageFilter{AccountID: 9, FolderID: f2})
	if t1 != 1 || t2 != 1 {
		t.Fatalf("folder view: %d %d want 1,1", t1, t2)
	}
}
