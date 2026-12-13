package store

import (
	"strings"
	"testing"
)

func TestMergeLabels(t *testing.T) {
	if got := mergeLabels("", []string{"重要", "客户"}); got != "重要,客户" {
		t.Fatalf("got %q", got)
	}
	if got := mergeLabels("重要", []string{"重要", "紧急"}); got != "重要,紧急" {
		t.Fatalf("dedupe failed: %q", got)
	}
}

func TestRuleMatch(t *testing.T) {
	cases := []struct {
		hay, op, val string
		want         bool
	}{
		{"Boss@Corp.com", "contains", "corp", true},
		{"Boss@Corp.com", "equals", "boss@corp.com", true},
		{"hello world", "startswith", "hello", true},
		{"hello", "contains", "", false},
		{"abc", "equals", "abd", false},
	}
	for _, c := range cases {
		if got := ruleMatch(c.hay, c.op, c.val); got != c.want {
			t.Errorf("ruleMatch(%q,%q,%q)=%v want %v", c.hay, c.op, c.val, got, c.want)
		}
	}
}

func TestRulesAndTemplatesCRUD(t *testing.T) {
	st, err := Open(t.TempDir()+"/t.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.CreateRule(&Rule{Name: "r", Enabled: true, Field: "from", Op: "contains", Value: "a", Action: "label", ActionArg: "x"})
	if err != nil || id == 0 {
		t.Fatalf("CreateRule: %v id=%d", err, id)
	}
	rules, err := st.ListRules()
	if err != nil || len(rules) != 1 {
		t.Fatalf("ListRules: %v len=%d", err, len(rules))
	}
	if err := st.DeleteRule(id); err != nil {
		t.Fatal(err)
	}
	tid, err := st.CreateTemplate(&Template{Name: "t", Subject: "s", Body: "b"})
	if err != nil || tid == 0 {
		t.Fatalf("CreateTemplate: %v", err)
	}
	ts, _ := st.ListTemplates()
	if len(ts) != 1 {
		t.Fatalf("ListTemplates len=%d", len(ts))
	}
	if _, err := st.CreateDraft(&Draft{AccountID: 1, ToAddrs: "a@b.com", Subject: "hi", Body: "x", ScheduledAt: 0}); err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	ds, _ := st.ListDrafts()
	if len(ds) != 1 {
		t.Fatalf("ListDrafts len=%d", len(ds))
	}
}

func TestApplyRules(t *testing.T) {
	st, err := Open(t.TempDir()+"/t.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateRule(&Rule{AccountID: 5, Name: "boss", Enabled: true, Field: "from", Op: "contains", Value: "boss", Action: "label", ActionArg: "重要"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRule(&Rule{AccountID: 0, Name: "star", Enabled: true, Field: "subject", Op: "contains", Value: "urgent", Action: "star"}); err != nil {
		t.Fatal(err)
	}
	msgID, err := st.InsertMessage(&Message{AccountID: 5, FolderID: 1, UID: 1, Subject: "urgent meeting", FromAddr: "boss@corp.com", ToAddrs: "me@x.com", BodyText: "hello", Date: 1})
	if err != nil || msgID == 0 {
		t.Fatalf("insert: %v id=%d", err, msgID)
	}
	st.ApplyRules(msgID, 5, "urgent meeting", "boss@corp.com", "me@x.com", "hello")
	m, err := st.GetMessage(msgID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Labels, "重要") {
		t.Errorf("label not applied: %q", m.Labels)
	}
	if !m.Starred {
		t.Error("star not applied")
	}
}
