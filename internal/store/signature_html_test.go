package store

import "testing"

func TestSignatureHTMLRoundtrip(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.CreateAccount(&Account{UserID: 1, Name: "a", Email: "a@x.com"}, "p")
	if err != nil {
		t.Fatal(err)
	}
	html := `<div>张三</div><img src="data:image/jpeg;base64,AAAA"/>`
	if err := st.UpdateAccountSignatureFull(id, "张三", html); err != nil {
		t.Fatal(err)
	}
	accs, err := st.ListAccounts(1)
	if err != nil || len(accs) != 1 {
		t.Fatal(err)
	}
	if accs[0].Signature != "张三" || accs[0].SignatureHTML != html {
		t.Fatalf("got sig=%q html=%q", accs[0].Signature, accs[0].SignatureHTML)
	}
}
