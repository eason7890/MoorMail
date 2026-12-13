package store

import (
	"os"
	"testing"
	"time"
)

func TestTrashUnreadMarkAllBackupSession(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// TrashMessage：无 trash 文件夹 → 彻底删除
	id, _ := st.InsertMessage(&Message{AccountID: 9, FolderID: 900, UID: 1, Subject: "x", Date: 1})
	if err := st.TrashMessage(id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetMessage(id); err == nil {
		t.Fatal("message should be deleted")
	}

	// SetUnread / MarkAllSeen
	id2, _ := st.InsertMessage(&Message{AccountID: 9, FolderID: 900, UID: 2, Subject: "y", Seen: true, Date: 2})
	_ = st.SetUnread(id2)
	if m, _ := st.GetMessage(id2); m.Seen {
		t.Fatal("expected unread")
	}
	if _, err := st.MarkAllSeen(MessageFilter{AccountID: 9}); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMessage(id2); !m.Seen {
		t.Fatal("expected seen after mark-all")
	}

	// Session 持久化
	_ = st.SaveSession("tok", 1, "admin", time.Now().Add(time.Hour).Unix())
	if rec, err := st.GetSession("tok"); err != nil || rec.Username != "admin" {
		t.Fatalf("session: %v %v", rec, err)
	}
	_ = st.DeleteSession("tok")
	if _, err := st.GetSession("tok"); err == nil {
		t.Fatal("session should be gone")
	}

	// Backup
	path := dir + "/bk.db"
	if err := st.BackupTo(path); err != nil {
		t.Fatalf("backup: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
}
