package store

import (
	"testing"
	"time"
)

func TestIMAPQueueRetryBackoff(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.EnqueueIMAPOp(IMAPOp{AccountID: 1, Op: "seen", FolderPath: "INBOX", UID: 5}); err != nil {
		t.Fatal(err)
	}
	n, _ := st.CountIMAPOps()
	if n != 1 {
		t.Fatalf("入队后 count=%d want 1", n)
	}
	ops, err := st.DueIMAPOps(1, time.Now().Unix()+1, 10)
	if err != nil || len(ops) != 1 {
		t.Fatalf("到期应取到 1 条: %v %v", ops, err)
	}
	op := ops[0]
	if op.Op != "seen" || op.UID != 5 || op.FolderPath != "INBOX" {
		t.Fatalf("队列入参不一致: %+v", op)
	}

	// 失败后应退避：立即可取应为 0 条
	if err := st.MarkIMAPOpFailed(op.ID, op.Attempts, "network"); err != nil {
		t.Fatal(err)
	}
	due, _ := st.DueIMAPOps(1, time.Now().Unix(), 10)
	if len(due) != 0 {
		t.Fatalf("失败后应退避不可立即重放, got %d", len(due))
	}
	// 2 分钟后退避到期，可取到且 attempts 递增
	due2, _ := st.DueIMAPOps(1, time.Now().Unix()+2*60, 10)
	if len(due2) != 1 {
		t.Fatalf("退避到期应取到 1 条, got %d", len(due2))
	}
	if due2[0].Attempts != 1 {
		t.Fatalf("attempts=%d want 1", due2[0].Attempts)
	}

	// 成功删除
	if err := st.MarkIMAPOpDone(op.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountIMAPOps(); n != 0 {
		t.Fatalf("完成后队列应为空, got %d", n)
	}
}

func TestClearFolderMessagesOnUIDValidity(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f, _ := st.UpsertFolder(&Folder{AccountID: 1, Name: "INBOX", Path: "INBOX"})
	id, _ := st.InsertMessage(&Message{AccountID: 1, FolderID: f, UID: 1, Subject: "a", Date: 1})
	if id == 0 {
		t.Fatal("insert failed")
	}
	if err := st.ClearFolderMessages(f); err != nil {
		t.Fatal(err)
	}
	if m, _ := st.GetMessage(id); m != nil {
		t.Fatal("messages should be cleared")
	}
}
