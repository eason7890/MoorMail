package mail

import "testing"

func TestIsVirtualFolder(t *testing.T) {
	cases := []struct {
		name  string
		attrs []string
		want  bool
	}{
		{"[Gmail]/所有邮件", nil, true},
		{"[Gmail]/重要", nil, true},
		{"[Gmail]/已加星标", nil, true},
		{"All Mail", []string{"\\All"}, true},
		{"Important", []string{"\\Important"}, true},
		{"INBOX", nil, false},
		{"[Gmail]/工作", nil, false},
		{"Sent", []string{"\\Sent"}, false},
	}
	for _, c := range cases {
		if got := isVirtualFolder(c.name, c.attrs); got != c.want {
			t.Errorf("isVirtualFolder(%q,%v)=%v want %v", c.name, c.attrs, got, c.want)
		}
	}
}
