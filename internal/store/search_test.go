package store

import "testing"

func TestFullTextSearch(t *testing.T) {
	st, err := Open(t.TempDir()+"/s.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 1, Subject: "今天天气很好", FromAddr: "a@x.com", BodyText: "晴朗", Date: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertMessage(&Message{AccountID: 1, FolderID: 1, UID: 2, Subject: "项目周报", FromAddr: "b@x.com", BodyText: "今天完成天气模块", Date: 200}); err != nil {
		t.Fatal(err)
	}

	// >=3 字走 FTS5 trigram
	_, total, err := st.ListMessages(MessageFilter{Search: "今天天气"})
	if err != nil {
		t.Fatal(err)
	}
	if total < 1 {
		t.Fatalf("fts search '今天天气' total=%d, want >=1", total)
	}

	// 2 字走 LIKE 兜底，应命中两条
	_, total2, err := st.ListMessages(MessageFilter{Search: "天气"})
	if err != nil {
		t.Fatal(err)
	}
	if total2 < 2 {
		t.Fatalf("like fallback '天气' total=%d, want >=2", total2)
	}

	// 英文
	_, total3, _ := st.ListMessages(MessageFilter{Search: "x.com"})
	if total3 < 1 {
		t.Fatalf("english search total=%d", total3)
	}
}
