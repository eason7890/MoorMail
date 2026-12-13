package store

import "testing"

func TestAccountSortOrder(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir+"/x.db", "k")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var ids []int64
	for _, n := range []string{"a", "b", "c"} {
		id, e := st.CreateAccount(&Account{UserID: 1, Name: n, Email: n + "@x.com"}, "p")
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, id)
	}
	accs, _ := st.ListAccounts(1)
	if len(accs) != 3 || accs[0].ID != ids[0] || accs[2].ID != ids[2] {
		t.Fatalf("initial order wrong: %+v", accs)
	}
	// 重排为 c,a,b
	if err := st.UpdateAccountSortOrder([]int64{ids[2], ids[0], ids[1]}); err != nil {
		t.Fatal(err)
	}
	accs, _ = st.ListAccounts(1)
	want := []int64{ids[2], ids[0], ids[1]}
	for i := range want {
		if accs[i].ID != want[i] {
			t.Fatalf("order[%d]=%d want %d (all=%+v)", i, accs[i].ID, want[i], accs)
		}
	}
	if got := st.NextAccountSortOrder(1); got != 3 {
		t.Fatalf("next sort order=%d want 3", got)
	}
}
