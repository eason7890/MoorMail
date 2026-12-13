package store

import "testing"

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSettings(map[string]string{"proxy": "socks5://127.0.0.1:1080", "page_size": "80"}); err != nil {
		t.Fatal(err)
	}
	m, err := st.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if m["proxy"] != "socks5://127.0.0.1:1080" || m["page_size"] != "80" {
		t.Fatalf("unexpected settings: %#v", m)
	}
	if st.GetSetting("proxy") != "socks5://127.0.0.1:1080" {
		t.Fatal("GetSetting mismatch")
	}
	// upsert 覆盖
	_ = st.SetSettings(map[string]string{"page_size": "120"})
	if st.GetSetting("page_size") != "120" {
		t.Fatal("upsert failed")
	}
}
