package store

import (
	"strings"
	"testing"
)

func TestThreadsNotesAttachments(t *testing.T) {
	st, err := Open(t.TempDir()+"/p1.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	a, _ := st.InsertMessage(&Message{AccountID: 7, FolderID: 1, UID: 1, MessageID: "<a@x>", Subject: "主题A", FromAddr: "alice@x.com", ToAddrs: "me@x.com", BodyText: "根邮件", Date: 100})
	b, _ := st.InsertMessage(&Message{AccountID: 7, FolderID: 1, UID: 2, MessageID: "<b@x>", Subject: "回复B", FromAddr: "bob@x.com", ToAddrs: "me@x.com", BodyText: "回复", Date: 200})
	c, _ := st.InsertMessage(&Message{AccountID: 7, FolderID: 1, UID: 3, MessageID: "<c@x>", Subject: "回复C", FromAddr: "carol@x.com", ToAddrs: "me@x.com", BodyText: "再回复", Date: 300})
	if a == 0 || b == 0 || c == 0 {
		t.Fatalf("insert ids %d %d %d", a, b, c)
	}

	st.AssignThread(a, 7, "<a@x>", "", "")
	st.AssignThread(b, 7, "<b@x>", "<a@x>", "<a@x>")
	st.AssignThread(c, 7, "<c@x>", "<b@x>", "<a@x> <b@x>")

	m, _ := st.GetMessage(b)
	if m.ThreadID == 0 {
		t.Fatal("thread not assigned")
	}
	th, err := st.GetThreadMessages(m.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(th) != 3 {
		t.Fatalf("thread messages = %d, want 3", len(th))
	}

	// note + searchable
	st.SetNote(a, "这是本地备注-独特词XYZ")
	if got := st.GetNote(a); !strings.Contains(got, "独特词XYZ") {
		t.Fatalf("note=%q", got)
	}
	_, total, _ := st.ListMessages(MessageFilter{Search: "独特词XYZ"})
	if total < 1 {
		t.Fatalf("note not searchable, total=%d", total)
	}

	// attachment center
	st.AddAttachment(&Attachment{MessageID: a, Filename: "报表.pdf", ContentType: "application/pdf", Size: 123, Path: "/tmp/x", Hash: "deadbeef"})
	list, err := st.ListAttachments(7, "application/pdf", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Filename != "报表.pdf" {
		t.Fatalf("attachments=%v", list)
	}

	// contact filter
	_, ct, _ := st.ListMessages(MessageFilter{Contact: "bob@x.com"})
	if ct < 1 {
		t.Fatalf("contact filter total=%d", ct)
	}
}
