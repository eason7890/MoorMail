package api

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"moormail/internal/mail"
	"moormail/internal/store"
)

type messageResp struct {
	*store.Message
	CalendarEvent *mail.CalendarEvent `json:"calendarEvent,omitempty"`
}

func (s *Server) calendarForMessage(m *store.Message) *mail.CalendarEvent {
	for _, a := range m.Attachments {
		ct := strings.ToLower(a.ContentType)
		if strings.Contains(ct, "calendar") || strings.HasSuffix(strings.ToLower(a.Filename), ".ics") {
			if apath, perr := s.resolvePath(a.Path); perr == nil {
				if b, err := os.ReadFile(apath); err == nil {
					if ev := mail.ParseICS(b); ev != nil {
						return ev
					}
				}
			}
		}
	}
	if strings.Contains(m.BodyText, "BEGIN:VCALENDAR") {
		if ev := mail.ParseICS([]byte(m.BodyText)); ev != nil {
			return ev
		}
	}
	return nil
}

type searchAdv struct {
	Search    string
	From      string
	HasAttach bool
	Unread    bool
	Starred   bool
}

func parseSearchSyntax(q string) searchAdv {
	var adv searchAdv
	var keep []string
	for _, t := range strings.Fields(q) {
		lt := strings.ToLower(t)
		switch {
		case strings.HasPrefix(lt, "from:"):
			adv.From = strings.TrimSpace(t[len("from:"):])
		case lt == "has:attach" || lt == "has:attachment" || lt == "has:attachments":
			adv.HasAttach = true
		case strings.HasPrefix(lt, "unread:"):
			v := t[len("unread:"):]
			adv.Unread = v == "1" || strings.EqualFold(v, "true")
		case strings.HasPrefix(lt, "starred:"):
			v := t[len("starred:"):]
			adv.Starred = v == "1" || strings.EqualFold(v, "true")
		default:
			keep = append(keep, t)
		}
	}
	adv.Search = strings.Join(keep, " ")
	return adv
}

func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"`
		Arg    string  `json:"arg"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	uid := userFrom(r).UserID
	for _, id := range req.IDs {
		if !s.accountOwnedMsg(uid, id) {
			denyOwnership(w)
			return
		}
	}
	// 批量操作会立刻改变本地 folder/UID，先记录各邮件的远端位置用于回写。
	type batchRec struct {
		acc  int64
		path string
		uid  uint32
	}
	recs := make([]batchRec, 0, len(req.IDs))
	for _, id := range req.IDs {
		if m, e := s.st.GetMessage(id); e == nil {
			p, _ := s.st.FolderPathByID(m.FolderID)
			recs = append(recs, batchRec{acc: m.AccountID, path: p, uid: m.UID})
		}
	}
	n, err := s.st.BatchMessages(req.IDs, req.Action, req.Arg)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	// 逐条回写远端 IMAP（断网则入队重放）。
	accts := map[int64]bool{}
	queue := func(acc int64, path string, u uint32, op, arg string) {
		if u == 0 || u >= 1000000000 || path == "" {
			return
		}
		if e := s.st.EnqueueIMAPOp(store.IMAPOp{AccountID: acc, Op: op, FolderPath: path, UID: u, Arg: arg}); e == nil {
			accts[acc] = true
		}
	}
	for _, rc := range recs {
		switch req.Action {
		case "read":
			queue(rc.acc, rc.path, rc.uid, "seen", "")
		case "unread":
			queue(rc.acc, rc.path, rc.uid, "unseen", "")
		case "star":
			queue(rc.acc, rc.path, rc.uid, "star", "")
		case "unstar":
			queue(rc.acc, rc.path, rc.uid, "unstar", "")
		case "move":
			var fid int64
			fmt.Sscanf(req.Arg, "%d", &fid)
			if f, e := s.st.GetFolder(fid); e == nil && f.Path != "" {
				queue(rc.acc, rc.path, rc.uid, "move", f.Path)
			}
		case "delete":
			trash := s.st.TrashFolderPath(rc.acc)
			if trash != "" && trash != rc.path {
				queue(rc.acc, rc.path, rc.uid, "move", trash)
			} else {
				queue(rc.acc, rc.path, rc.uid, "delete", "")
			}
		}
	}
	for a := range accts {
		accID := a
		s.goBackground(func() { s.flushIMAPQueue(accID) })
	}
	writeJSON(w, 200, map[string]any{"ok": true, "affected": n})
}

func (s *Server) handleContactsExportCSV(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListContacts()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=contacts.csv")
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"name", "email", "phone", "org", "note"})
	for _, c := range list {
		_ = cw.Write([]string{c.Name, c.Email, c.Phone, c.Org, c.Note})
	}
	cw.Flush()
}

func (s *Server) handleContactsImport(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeErr(w, 400, "上传解析失败")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "缺少文件")
		return
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, 8<<20))
	text := string(data)
	var list []store.Contact
	if strings.Contains(strings.ToUpper(text), "BEGIN:VCARD") {
		list = parseVCards(text)
	} else {
		list = parseContactsCSV(text)
	}
	n, err := s.st.AddContactsFromList(list)
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "imported": n})
}

func parseContactsCSV(text string) []store.Contact {
	r := csv.NewReader(strings.NewReader(text))
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil
	}
	idx := map[string]int{"name": 0, "email": 1, "phone": 2, "org": 3, "note": 4}
	start := 0
	header := false
	for i, c := range rows[0] {
		lc := strings.ToLower(strings.TrimSpace(c))
		if lc == "email" || lc == "邮箱" || lc == "e-mail" {
			header = true
		}
		_ = i
	}
	if header {
		idx = map[string]int{}
		for i, c := range rows[0] {
			lc := strings.ToLower(strings.TrimSpace(c))
			switch lc {
			case "name", "姓名", "display name", "full name":
				idx["name"] = i
			case "email", "邮箱", "e-mail", "email address":
				idx["email"] = i
			case "phone", "电话", "mobile", "手机":
				idx["phone"] = i
			case "org", "company", "公司", "组织":
				idx["org"] = i
			case "note", "备注":
				idx["note"] = i
			}
		}
		start = 1
	}
	var out []store.Contact
	get := func(row []string, k string) string {
		if i, ok := idx[k]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	for _, row := range rows[start:] {
		c := store.Contact{Name: get(row, "name"), Email: get(row, "email"), Phone: get(row, "phone"), Org: get(row, "org"), Note: get(row, "note"), Source: "import"}
		if c.Email != "" {
			out = append(out, c)
		}
	}
	return out
}

func parseVCards(text string) []store.Contact {
	var out []store.Contact
	text = strings.ReplaceAll(text, "\r\n", "\n")
	blocks := strings.Split(text, "BEGIN:VCARD")
	for _, b := range blocks {
		if !strings.Contains(strings.ToUpper(b), "END:VCARD") && !strings.Contains(b, "EMAIL") {
			continue
		}
		c := store.Contact{Source: "import"}
		for _, ln := range strings.Split(b, "\n") {
			up := strings.ToUpper(strings.TrimSpace(ln))
			val := ""
			if i := strings.Index(ln, ":"); i >= 0 {
				val = strings.TrimSpace(ln[i+1:])
			}
			switch {
			case strings.HasPrefix(up, "FN"):
				c.Name = val
			case strings.HasPrefix(up, "EMAIL"):
				if c.Email == "" {
					c.Email = val
				}
			case strings.HasPrefix(up, "TEL"):
				if c.Phone == "" {
					c.Phone = val
				}
			case strings.HasPrefix(up, "ORG"):
				c.Org = val
			case strings.HasPrefix(up, "NOTE"):
				c.Note = val
			}
		}
		if c.Email != "" {
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) handleRSVP(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	_ = readJSON(w, r, &req)
	partstat := "ACCEPTED"
	switch strings.ToLower(req.Status) {
	case "accepted", "accept", "yes":
		partstat = "ACCEPTED"
	case "tentative", "maybe":
		partstat = "TENTATIVE"
	case "declined", "decline", "no":
		partstat = "DECLINED"
	}
	m, err := s.st.GetMessage(id)
	if err != nil {
		writeErr(w, 404, "邮件不存在")
		return
	}
	ev := s.calendarForMessage(m)
	if ev == nil || ev.Organizer == "" {
		writeErr(w, 400, "该邮件没有可回复的会议邀请")
		return
	}
	acc, err := s.st.GetAccount(m.AccountID)
	if err != nil {
		writeErr(w, 404, "账号不存在")
		return
	}
	plainPass := ""
	if acc.AuthType != "oauth2" {
		p, err := s.st.Cipher.Decrypt(acc.PasswordEnc)
		if err != nil {
			writeErr(w, 500, "账号凭据解密失败")
			return
		}
		plainPass = p
	} else if err := s.ensureFreshToken(acc); err != nil {
		writeInternalErr(w, err)
		return
	}
	ics := mail.BuildICSReply(ev, acc.Email, partstat)
	dir := filepath.Join(s.cfg.DataDir, "tmp")
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, fmt.Sprintf("rsvp_%d.ics", time.Now().UnixNano()))
	if err := os.WriteFile(path, []byte(ics), 0o600); err != nil {
		writeErr(w, 500, "生成回执失败")
		return
	}
	defer os.Remove(path)
	subject := "回复会议邀请：" + ev.Summary
	msg := mail.OutgoingMessage{
		From: acc.Email, FromName: acc.Name,
		To:          []string{ev.Organizer},
		Subject:     subject,
		Text:        "已回复会议邀请：" + partstat,
		Attachments: []mail.OutgoingAttachment{{Path: path, Filename: "reply.ics", ContentType: "text/calendar"}},
	}
	if ev.UID != "" {
		msg.InReplyTo = ev.UID
	}
	if err := mail.SendMail(acc, plainPass, msg); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "status": partstat})
}

// collectRecipients 发信成功后自动沉淀往来联系人。
func (s *Server) collectRecipients(acc *store.Account, msg mail.OutgoingMessage) {
	if acc != nil && acc.Email != "" {
		_, _ = s.st.EnsureContactAuto(acc.Name, acc.Email)
	}
	addrs := append(append(append([]string{}, msg.To...), msg.Cc...), msg.Bcc...)
	for _, e := range addrs {
		e = strings.TrimSpace(e)
		if e != "" {
			_, _ = s.st.EnsureContactAuto("", e)
		}
	}
}

// splitAddrList 拆分逗号/分号分隔的地址。
func splitAddrList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
