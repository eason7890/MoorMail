package store

import (
	"strings"
	"testing"
)

func TestCleanMessageTextNoise(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _ := st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 1,
		Subject:  "x",
		BodyText: "body { margin: 0; font-family: Arial } /** Google webfonts */ 真正的正文内容",
		Snippet:  "body { margin: 0; font-family: Arial }",
		Date:     1})
	if id == 0 {
		t.Fatal("insert failed")
	}
	n, err := st.CleanMessageTextNoise()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("cleaned=%d want 1", n)
	}
	m, _ := st.GetMessage(id)
	if strings.Contains(m.BodyText, "margin") || strings.Contains(m.BodyText, "Google webfonts") || strings.Contains(m.BodyText, "{") {
		t.Fatalf("body still noisy: %q", m.BodyText)
	}
	if !strings.Contains(m.BodyText, "真正的正文内容") {
		t.Fatalf("body content lost: %q", m.BodyText)
	}
}
