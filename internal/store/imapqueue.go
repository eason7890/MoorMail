package store

import "time"

// IMAPOp 是一条需要回写远端 IMAP 的本地操作（离线重试队列）。
// Op 取值：seen | unseen | star | unstar | move | delete | append_sent。
type IMAPOp struct {
	ID            int64  `json:"id"`
	AccountID     int64  `json:"accountId"`
	Op            string `json:"op"`
	FolderPath    string `json:"folderPath"` // 远端源文件夹路径（flag/move/delete 用）
	UID           uint32 `json:"uid"`        // 远端 UID；本地 UID(>=1e9) 不入队
	Arg           string `json:"arg"`        // move 目标文件夹路径 / append_sent 目标 Sent 路径
	RawPath       string `json:"rawPath"`    // append_sent 的本地 .eml 路径
	Attempts      int    `json:"attempts"`
	NextAttemptAt int64  `json:"nextAttemptAt"`
	LastError     string `json:"lastError"`
}

// migrateIMAPQueue 建立 IMAP 回写重试队列表（幂等）。
func (s *Store) migrateIMAPQueue() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS imap_sync_queue (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER NOT NULL,
  op TEXT NOT NULL,
  folder_path TEXT DEFAULT '',
  uid INTEGER DEFAULT 0,
  arg TEXT DEFAULT '',
  raw_path TEXT DEFAULT '',
  attempts INTEGER DEFAULT 0,
  next_attempt_at INTEGER DEFAULT 0,
  last_error TEXT DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_imapq_due ON imap_sync_queue(next_attempt_at);
CREATE INDEX IF NOT EXISTS idx_imapq_acc ON imap_sync_queue(account_id);
`)
	return err
}

// EnqueueIMAPOp 将一次远端回写操作持久化入队（用于断网/超时后后台重放）。
func (s *Store) EnqueueIMAPOp(op IMAPOp) error {
	_, err := s.db.Exec(`INSERT INTO imap_sync_queue
(account_id,op,folder_path,uid,arg,raw_path,attempts,next_attempt_at,last_error,created_at)
VALUES(?,?,?,?,?,?,0,?,?,?)`,
		op.AccountID, op.Op, op.FolderPath, op.UID, op.Arg, op.RawPath, time.Now().Unix(), "", time.Now().Unix())
	return err
}

// DueIMAPOps 取出到期可重放的队列项（按 id 顺序，最多 limit 条）。
func (s *Store) DueIMAPOps(accountID int64, now int64, limit int) ([]IMAPOp, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT id,account_id,op,COALESCE(folder_path,''),COALESCE(uid,0),COALESCE(arg,''),COALESCE(raw_path,''),COALESCE(attempts,0),COALESCE(next_attempt_at,0),COALESCE(last_error,'')
FROM imap_sync_queue WHERE account_id=? AND next_attempt_at<=? ORDER BY id LIMIT ?`, accountID, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IMAPOp
	for rows.Next() {
		var o IMAPOp
		if err := rows.Scan(&o.ID, &o.AccountID, &o.Op, &o.FolderPath, &o.UID, &o.Arg, &o.RawPath, &o.Attempts, &o.NextAttemptAt, &o.LastError); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// MarkIMAPOpDone 删除已成功重放的队列项。
func (s *Store) MarkIMAPOpDone(id int64) error {
	_, err := s.db.Exec(`DELETE FROM imap_sync_queue WHERE id=?`, id)
	return err
}

// MarkIMAPOpFailed 记录失败并按指数退避安排下次重试（上限 30 分钟）。
func (s *Store) MarkIMAPOpFailed(id int64, attempts int, errMsg string) error {
	backoff := time.Minute
	for i := 0; i < attempts && backoff < 30*time.Minute; i++ {
		backoff *= 2
	}
	if backoff > 30*time.Minute {
		backoff = 30 * time.Minute
	}
	next := time.Now().Add(backoff).Unix()
	_, err := s.db.Exec(`UPDATE imap_sync_queue SET attempts=?, next_attempt_at=?, last_error=? WHERE id=?`,
		attempts+1, next, errMsg, id)
	return err
}

// DeleteIMAPOpsForAccount 删除某账号全部待重放项（账号删除时调用）。
func (s *Store) DeleteIMAPOpsForAccount(accountID int64) error {
	_, err := s.db.Exec(`DELETE FROM imap_sync_queue WHERE account_id=?`, accountID)
	return err
}

// CountIMAPOps 返回队列长度（测试/诊断用）。
func (s *Store) CountIMAPOps() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM imap_sync_queue`).Scan(&n)
	return n, err
}

// ───────────────────────── 远端状态同步所需的查询 ─────────────────────────

// FolderPathByID 返回文件夹的远端路径（用于定位 flag/move/delete 的源文件夹）。
func (s *Store) FolderPathByID(folderID int64) (string, error) {
	var p string
	err := s.db.QueryRow(`SELECT COALESCE(path,'') FROM folders WHERE id=?`, folderID).Scan(&p)
	return p, err
}

// SentFolderPath 返回账号的已发送文件夹远端路径（无则返回空串）。
func (s *Store) SentFolderPath(accountID int64) string {
	var p string
	_ = s.db.QueryRow(`SELECT path FROM folders WHERE account_id=? AND (special='sent' OR lower(name) IN ('sent','sent items','已发送','已发送邮件')) ORDER BY (special='sent') DESC, id LIMIT 1`, accountID).Scan(&p)
	return p
}

// TrashFolderPath 返回账号的回收站文件夹远端路径（无则返回空串）。
func (s *Store) TrashFolderPath(accountID int64) string {
	var p string
	_ = s.db.QueryRow(`SELECT path FROM folders WHERE account_id=? AND (special='trash' OR lower(name) IN ('trash','deleted items','deleted','已删除','已删除邮件')) ORDER BY (special='trash') DESC, id LIMIT 1`, accountID).Scan(&p)
	return p
}

// ListLocalUIDs 返回某文件夹本地已入库的真实 IMAP UID（<1e9，排除导入产生的本地 UID）。
func (s *Store) ListLocalUIDs(folderID int64) ([]uint32, error) {
	rows, err := s.db.Query(`SELECT uid FROM messages WHERE folder_id=? AND uid>0 AND uid<1000000000`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var u uint32
		if rows.Scan(&u) == nil {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

// PurgeByUIDs 删除某文件夹中指定 UID 的邮件及其附属数据（服务端已删除/移走的邮件）。
func (s *Store) PurgeByUIDs(folderID int64, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for _, uid := range uids {
		var id int64
		if e := tx.QueryRow(`SELECT id FROM messages WHERE folder_id=? AND uid=?`, folderID, uid).Scan(&id); e != nil {
			continue
		}
		_, _ = tx.Exec(`DELETE FROM mail_fts WHERE rowid=?`, id)
		_, _ = tx.Exec(`DELETE FROM attachments WHERE message_id=?`, id)
		_, _ = tx.Exec(`DELETE FROM notes WHERE message_id=?`, id)
		_, _ = tx.Exec(`DELETE FROM messages WHERE id=?`, id)
	}
	if e := tx.Commit(); e != nil {
		return e
	}
	s.RecomputeUnread(folderID)
	return nil
}

// ClearFolderMessages 清空某文件夹全部本地邮件（UIDVALIDITY 变更后重拉前调用）。
func (s *Store) ClearFolderMessages(folderID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec(`DELETE FROM mail_fts WHERE rowid IN (SELECT id FROM messages WHERE folder_id=?)`, folderID)
	_, _ = tx.Exec(`DELETE FROM attachments WHERE message_id IN (SELECT id FROM messages WHERE folder_id=?)`, folderID)
	_, _ = tx.Exec(`DELETE FROM notes WHERE message_id IN (SELECT id FROM messages WHERE folder_id=?)`, folderID)
	if _, e := tx.Exec(`DELETE FROM messages WHERE folder_id=?`, folderID); e != nil {
		_ = tx.Rollback()
		return e
	}
	if e := tx.Commit(); e != nil {
		return e
	}
	s.RecomputeUnread(folderID)
	return nil
}
