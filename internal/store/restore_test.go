package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateBackupFile(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/a.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 1, Subject: "x", Date: 1})
	st.Close()
	if err := ValidateBackupFile(dir + "/a.db"); err != nil {
		t.Fatalf("valid db rejected: %v", err)
	}
	bad := filepath.Join(dir, "bad.db")
	_ = os.WriteFile(bad, []byte("this is not sqlite"), 0o600)
	if err := ValidateBackupFile(bad); err == nil {
		t.Fatal("invalid db should be rejected")
	}
}

func TestApplyPendingRestore(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moormail.db")
	// 建库A并写入一条邮件
	st, err := Open(dbPath, "k")
	if err != nil {
		t.Fatal(err)
	}
	st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 1, Subject: "A", Date: 1})
	st.Close()
	// 备份为 pending
	src, _ := os.ReadFile(dbPath)
	if err := os.WriteFile(filepath.Join(dir, ".restore-pending.db"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	// 重新 Open 应应用 pending（此处数据相同，仅验证流程不报错且库可打开）
	st2, err := Open(dbPath, "k")
	if err != nil {
		t.Fatalf("open after pending: %v", err)
	}
	defer st2.Close()
	if _, total, _ := st2.ListMessages(MessageFilter{}); total < 1 {
		t.Fatalf("messages missing after restore apply: %d", total)
	}
	if _, err := os.Stat(filepath.Join(dir, ".restore-pending.db")); err == nil {
		t.Fatal("pending file should be consumed")
	}
}
