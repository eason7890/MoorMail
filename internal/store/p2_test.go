package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTOTPAndGC(t *testing.T) {
	st, err := Open(t.TempDir()+"/p2.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnsureAdmin("admin", "h"); err != nil {
		t.Fatal(err)
	}
	u, _ := st.GetUserByUsername("admin")
	if err := st.SetTOTP(u.ID, "ABCDEF", true); err != nil {
		t.Fatal(err)
	}
	u2, _ := st.GetUserByUsername("admin")
	if !u2.TOTPEnabled || u2.TOTPSecret != "ABCDEF" {
		t.Fatalf("totp not saved: %+v", u2)
	}
	_ = st.ClearTOTP(u.ID)
	u3, _ := st.GetUserByUsername("admin")
	if u3.TOTPEnabled {
		t.Fatal("totp not cleared")
	}

	// raw paths
	if _, err := st.InsertMessage(&Message{AccountID: 3, FolderID: 1, UID: 1, Subject: "x", RawPath: "/tmp/a.eml", Date: 1}); err != nil {
		t.Fatal(err)
	}
	refs, _ := st.MessageRawPaths(3)
	if len(refs) != 1 {
		t.Fatalf("raw paths=%d", len(refs))
	}

	// GC: one unreferenced file deleted
	dir := t.TempDir()
	orphan := filepath.Join(dir, "orphan.bin")
	_ = os.WriteFile(orphan, []byte("12345"), 0o644)
	removed, freed, err := st.CollectAttachmentGarbage(dir)
	if err != nil || removed != 1 || freed != 5 {
		t.Fatalf("gc removed=%d freed=%d err=%v", removed, freed, err)
	}
}
