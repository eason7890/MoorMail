package store

import (
	"database/sql"
	"strings"
	"time"
)

// migrateP1 建会话/备注表，并补 messages 的会话相关列。
func (s *Store) migrateP1() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS notes(
  message_id INTEGER PRIMARY KEY, body TEXT, updated_at INTEGER
);
CREATE TABLE IF NOT EXISTS threads(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER, root_message_id TEXT, subject_norm TEXT, last_date INTEGER
);
CREATE INDEX IF NOT EXISTS idx_thread_root ON threads(account_id, root_message_id);
`)
	if err != nil {
		return err
	}
	for _, c := range []struct{ table, col, typ string }{
		{"messages", "in_reply_to", "TEXT"},
		{"messages", "refs", "TEXT"},
		{"messages", "thread_id", "INTEGER DEFAULT 0"},
	} {
		if err := s.ensureColumn(c.table, c.col, c.typ); err != nil {
			return err
		}
	}
	return nil
}

// ---------- 会话聚合 ----------

// AssignThread 依据 References/In-Reply-To 把邮件归入会话线程。
func (s *Store) AssignThread(msgID, accountID int64, messageID, inReplyTo, refs string) {
	parentMID := ""
	if refs != "" {
		parts := strings.Fields(refs)
		if len(parts) > 0 {
			parentMID = parts[len(parts)-1]
		}
	}
	if parentMID == "" {
		parentMID = inReplyTo
	}
	var threadID int64
	if parentMID != "" {
		_ = s.db.QueryRow(`SELECT thread_id FROM messages WHERE account_id=? AND message_id=? AND thread_id>0 ORDER BY id LIMIT 1`, accountID, parentMID).Scan(&threadID)
	}
	root := parentMID
	if root == "" {
		root = messageID
	}
	if threadID == 0 && root != "" {
		_ = s.db.QueryRow(`SELECT id FROM threads WHERE account_id=? AND root_message_id=? LIMIT 1`, accountID, root).Scan(&threadID)
	}
	if threadID == 0 {
		res, ierr := s.db.Exec(`INSERT INTO threads(account_id,root_message_id,subject_norm,last_date) VALUES(?,?,?,?)`, accountID, root, "", time.Now().Unix())
		if ierr != nil {
			return
		}
		threadID, _ = res.LastInsertId()
	}
	_, _ = s.db.Exec(`UPDATE messages SET thread_id=?, in_reply_to=?, refs=? WHERE id=?`, threadID, inReplyTo, refs, msgID)
	_, _ = s.db.Exec(`UPDATE threads SET last_date=? WHERE id=?`, time.Now().Unix(), threadID)
}

// BackfillThreads 给尚无会话的存量邮件补分线程。
func (s *Store) BackfillThreads() {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE COALESCE(thread_id,0)=0`).Scan(&n); err != nil || n == 0 {
		return
	}
	rows, err := s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(message_id,''),COALESCE(in_reply_to,''),COALESCE(refs,'') FROM messages WHERE COALESCE(thread_id,0)=0 ORDER BY COALESCE(date,0) ASC, id ASC`)
	if err != nil {
		return
	}
	type rec struct {
		id, acc        int64
		mid, irt, refs string
	}
	var list []rec
	for rows.Next() {
		var r rec
		if rows.Scan(&r.id, &r.acc, &r.mid, &r.irt, &r.refs) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	for _, r := range list {
		s.AssignThread(r.id, r.acc, r.mid, r.irt, r.refs)
	}
}

const threadMsgCols = "id,COALESCE(account_id,0),COALESCE(folder_id,0),COALESCE(uid,0),COALESCE(message_id,''),COALESCE(subject,''),COALESCE(from_name,''),COALESCE(from_addr,''),COALESCE(to_addrs,''),COALESCE(cc_addrs,''),COALESCE(date,0),COALESCE(flags,''),COALESCE(size,0),COALESCE(snippet,''),COALESCE(has_attach,0),COALESCE(seen,0),COALESCE(created_at,0),COALESCE(labels,''),COALESCE(starred,0),COALESCE(thread_id,0)"

func scanThreadMsg(sc interface{ Scan(...any) error }) (*Message, error) {
	m := &Message{}
	var hasAtt, seen, starred int
	err := sc.Scan(&m.ID, &m.AccountID, &m.FolderID, &m.UID, &m.MessageID, &m.Subject, &m.FromName, &m.FromAddr, &m.ToAddrs, &m.CcAddrs, &m.Date, &m.Flags, &m.Size, &m.Snippet, &hasAtt, &seen, &m.CreatedAt, &m.Labels, &starred, &m.ThreadID)
	if err != nil {
		return nil, err
	}
	m.HasAttach = hasAtt == 1
	m.Seen = seen == 1
	m.Starred = starred == 1
	return m, nil
}

// GetThreadMessages 返回同一会话的所有邮件（按时间升序）。
func (s *Store) GetThreadMessages(threadID int64) ([]Message, error) {
	rows, err := s.db.Query(`SELECT `+threadMsgCols+` FROM messages WHERE thread_id=? ORDER BY COALESCE(date,0) ASC, id ASC`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		m, err := scanThreadMsg(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// ---------- 本地备注 ----------

func (s *Store) GetNote(msgID int64) string {
	var b string
	_ = s.db.QueryRow(`SELECT COALESCE(body,'') FROM notes WHERE message_id=?`, msgID).Scan(&b)
	return b
}

func (s *Store) SetNote(msgID int64, body string) error {
	_, err := s.db.Exec(`INSERT INTO notes(message_id,body,updated_at) VALUES(?,?,?)
ON CONFLICT(message_id) DO UPDATE SET body=excluded.body, updated_at=excluded.updated_at`, msgID, body, time.Now().Unix())
	s.reindexOne(msgID)
	return err
}

func (s *Store) reindexOne(id int64) {
	var subj, from, body string
	if err := s.db.QueryRow(`SELECT COALESCE(subject,''),COALESCE(from_name,'')||' '||COALESCE(from_addr,'')||' '||COALESCE(to_addrs,''),COALESCE(body_text,'') FROM messages WHERE id=?`, id).Scan(&subj, &from, &body); err != nil {
		return
	}
	note := s.GetNote(id)
	s.ftsUpsert(id, subj, from, body+" "+note)
}

// ---------- 附件中心 ----------

type AttachmentListItem struct {
	ID          int64  `json:"id"`
	MessageID   int64  `json:"messageId"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	Hash        string `json:"hash"`
	Subject     string `json:"subject"`
	FromAddr    string `json:"fromAddr"`
	Date        int64  `json:"date"`
}

// ListAttachments 附件中心检索：按账号/用户/类型前缀/文件名。
func (s *Store) ListAttachments(accountID int64, typePrefix, q string, limit int, ownerUserID int64) ([]AttachmentListItem, error) {
	where := []string{"1=1"}
	args := []any{}
	if accountID > 0 {
		where = append(where, "m.account_id=?")
		args = append(args, accountID)
	}
	if ownerUserID > 0 {
		where = append(where, "m.account_id IN (SELECT id FROM accounts WHERE user_id=?)")
		args = append(args, ownerUserID)
	}
	if typePrefix != "" {
		where = append(where, "a.content_type LIKE ?")
		args = append(args, typePrefix+"%")
	}
	if q != "" {
		where = append(where, "a.filename LIKE ?")
		args = append(args, "%"+q+"%")
	}
	if limit <= 0 {
		limit = 200
	}
	args = append(args, limit)
	rows, err := s.db.Query(`SELECT a.id,a.message_id,COALESCE(a.filename,''),COALESCE(a.content_type,''),COALESCE(a.size,0),COALESCE(a.hash,''),COALESCE(m.subject,''),COALESCE(m.from_addr,''),COALESCE(m.date,0)
FROM attachments a JOIN messages m ON m.id=a.message_id WHERE `+strings.Join(where, " AND ")+` ORDER BY COALESCE(m.date,0) DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AttachmentListItem
	for rows.Next() {
		var it AttachmentListItem
		if err := rows.Scan(&it.ID, &it.MessageID, &it.Filename, &it.ContentType, &it.Size, &it.Hash, &it.Subject, &it.FromAddr, &it.Date); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// AttachmentsByIDs 取多个附件（用于批量打包 ZIP）。
func (s *Store) AttachmentsByIDs(ids []int64) ([]Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT id,message_id,COALESCE(filename,''),COALESCE(content_type,''),COALESCE(size,0),path,COALESCE(hash,'') FROM attachments WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.Size, &a.Path, &a.Hash); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// localUID 为目标文件夹分配一个不会与 IMAP 真实 UID 冲突的本地 UID（高位正整数序列，>=1e9）。
func (s *Store) localUID(tx *sql.Tx, folderID int64) (int64, error) {
	const base int64 = 1000000000
	var max sql.NullInt64
	if err := tx.QueryRow(`SELECT MAX(uid) FROM messages WHERE folder_id=?`, folderID).Scan(&max); err != nil {
		return 0, err
	}
	if max.Valid && max.Int64 >= base {
		return max.Int64 + 1, nil
	}
	return base + 1, nil
}

// MoveMessage 把邮件移动到指定文件夹（不改变已读状态）。
func (s *Store) MoveMessage(id, folderID int64) error { return s.moveMessage(id, folderID, false) }

// moveMessage 移动邮件：分配新本地 UID 避免 UNIQUE 冲突；markSeen 时同事务标记已读；重算源/目标未读。
func (s *Store) moveMessage(id, folderID int64, markSeen bool) error {
	var oldFolder int64
	if err := s.db.QueryRow(`SELECT COALESCE(folder_id,0) FROM messages WHERE id=?`, id).Scan(&oldFolder); err != nil {
		return err
	}
	if oldFolder == folderID {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	newUID, err := s.localUID(tx, folderID)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	var uerr error
	if markSeen {
		_, uerr = tx.Exec(`UPDATE messages SET folder_id=?, uid=?, seen=1 WHERE id=?`, folderID, newUID, id)
	} else {
		_, uerr = tx.Exec(`UPDATE messages SET folder_id=?, uid=? WHERE id=?`, folderID, newUID, id)
	}
	if uerr != nil {
		_ = tx.Rollback()
		return uerr
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.RecomputeUnread(oldFolder)
	s.RecomputeUnread(folderID)
	return nil
}
