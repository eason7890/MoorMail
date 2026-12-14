package main

import (
	"crypto/tls"
	"fmt"
	"os"
	"strings"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/responses"

	"moormail/internal/config"
	"moormail/internal/store"
)

func main() {
	cfg := config.Load()
	st, err := store.Open(cfg.DataDir+"/moormail.db", cfg.Secret)
	if err != nil {
		panic(err)
	}
	defer st.Close()
	accs, _ := st.ListAllAccounts()
	needle := "126"
	if len(os.Args) > 1 {
		needle = os.Args[1]
	}
	var acc *store.Account
	for i := range accs {
		if strings.Contains(accs[i].Email, needle) {
			acc = &accs[i]
			break
		}
	}
	if acc == nil {
		fmt.Println("no account matching", needle)
		for _, a := range accs {
			fmt.Println("  have:", a.Email)
		}
		return
	}
	pass, _ := st.Cipher.Decrypt(acc.PasswordEnc)
	fmt.Printf("account=%s host=%s:%d ssl=%v user=%s\n", acc.Email, acc.IMAPHost, acc.IMAPPort, acc.IMAPSSL, acc.Username)

	c, err := client.DialTLS(fmt.Sprintf("%s:%d", acc.IMAPHost, acc.IMAPPort), &tls.Config{ServerName: acc.IMAPHost})
	if err != nil {
		fmt.Println("dial err:", err)
		return
	}
	defer c.Logout()
	if err := c.Login(acc.Username, pass); err != nil {
		fmt.Println("login err:", err)
		return
	}
	fmt.Println("login OK")

	// 发送 ID 命令（网易 126/163 需要）
	idCmd := &imap.Command{Name: "ID", Arguments: []interface{}{[]interface{}{"name", "moormail", "version", "2.0.1", "vendor", "moormail"}}}
	if stt, err := c.Execute(idCmd, responses.HandlerFunc(func(resp imap.Resp) error { return nil })); err != nil {
		fmt.Println("ID err:", err)
	} else {
		fmt.Println("ID sent:", stt != nil)
	}

	// list
	mbs := make(chan *imap.MailboxInfo, 50)
	done := make(chan error, 1)
	go func() { done <- c.List("", "*", mbs) }()
	for m := range mbs {
		fmt.Println("  folder:", m.Name, m.Attributes)
	}
	fmt.Println("list err:", <-done)

	// select INBOX
	s, err := c.Select("INBOX", true)
	if err != nil {
		fmt.Println("select INBOX err:", err)
		return
	}
	fmt.Printf("INBOX messages=%d unseen=%d uidvalidity=%d uidnext=%d\n", s.Messages, s.Unseen, s.UidValidity, s.UidNext)
	if s.Messages > 0 {
		n := s.Messages
		if n > 5 {
			n = 5
		}
		seq := new(imap.SeqSet)
		seq.AddRange(1, n)
		msgs := make(chan *imap.Message, 10)
		d2 := make(chan error, 1)
		go func() { d2 <- c.Fetch(seq, []imap.FetchItem{imap.FetchEnvelope, imap.FetchUid}, msgs) }()
		for m := range msgs {
			sub := ""
			if m.Envelope != nil {
				sub = m.Envelope.Subject
			}
			fmt.Println("  msg uid", m.Uid, "subj", sub)
		}
		fmt.Println("fetch err:", <-d2)
	}
	// also list STATUS of a few folders
	for _, name := range []string{"INBOX", "已发送", "收件箱"} {
		items := []imap.StatusItem{imap.StatusMessages, imap.StatusUnseen, imap.StatusUidNext}
		if stt, err := c.Status(name, items); err == nil {
			fmt.Printf("STATUS %s messages=%d unseen=%d\n", name, stt.Messages, stt.Unseen)
		}
	}
}
