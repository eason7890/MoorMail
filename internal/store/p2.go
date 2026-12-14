package store

import (
	"os"
	"path/filepath"
	"strings"
)

func (s *Store) SetTOTP(userID int64, secret string, enabled bool) error {
	enc, err := s.Cipher.Encrypt(secret)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE users SET totp_secret=?, totp_enabled=? WHERE id=?`, enc, b2i(enabled), userID)
	return err
}

func (s *Store) ClearTOTP(userID int64) error {
	_, err := s.db.Exec(`UPDATE users SET totp_secret='', totp_enabled=0 WHERE id=?`, userID)
	return err
}

type RawRef struct {
	ID   int64
	Path string
}

// MessageRawPaths 返回某账号所有已归档 .eml 的路径（用于导出 mbox）。
func (s *Store) MessageRawPaths(accountID int64) ([]RawRef, error) {
	rows, err := s.db.Query(`SELECT id, COALESCE(raw_path,'') FROM messages WHERE account_id=? AND COALESCE(raw_path,'')<>'' ORDER BY COALESCE(date,0) ASC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RawRef
	for rows.Next() {
		var r RawRef
		if rows.Scan(&r.ID, &r.Path) == nil && r.Path != "" {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// CollectAttachmentGarbage 删除附件目录中未被任何 attachments 引用记录的 CAS 文件。
func (s *Store) CollectAttachmentGarbage(baseDir string) (removed int, freed int64, err error) {
	rows, err := s.db.Query(`SELECT COALESCE(path,'') FROM attachments`)
	if err != nil {
		return 0, 0, err
	}
	ref := map[string]bool{}
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil && p != "" {
			ref[p] = true
		}
	}
	rows.Close()
	rootParent := filepath.Dir(baseDir)
	_ = filepath.Walk(baseDir, func(path string, info os.FileInfo, e error) error {
		if e != nil || info == nil || info.IsDir() {
			return nil
		}
		key := path
		if r, e2 := filepath.Rel(rootParent, path); e2 == nil {
			key = r
		}
		if !ref[key] {
			if os.Remove(path) == nil {
				removed++
				freed += info.Size()
			}
		}
		return nil
	})
	return removed, freed, nil
}

// NextUID 取某文件夹下一个可用 UID（用于导入）。
func (s *Store) NextUID(folderID int64) uint32 {
	var n uint32
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(uid),0)+1 FROM messages WHERE folder_id=?`, folderID).Scan(&n)
	if n == 0 {
		n = 1
	}
	return n
}

// NextLocalUID 为导入邮件分配高位本地 UID（>=1e9），与 IMAP 真实 UID 隔离，避免后续同步冲突丢信。
func (s *Store) NextLocalUID(folderID int64) uint32 {
	const base int64 = 1000000000
	var max int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(uid),0) FROM messages WHERE folder_id=?`, folderID).Scan(&max)
	if max >= base {
		return uint32(max + 1)
	}
	return uint32(base + 1)
}

// UpdateAccount 更新账号配置；newPlainPass 非空则重设密码（重新加密）。
func (s *Store) UpdateAccount(a *Account, newPlainPass string) error {
	if newPlainPass != "" {
		enc, err := s.Cipher.Encrypt(newPlainPass)
		if err != nil {
			return err
		}
		_, err = s.db.Exec(`UPDATE accounts SET name=?,email=?,provider=?,imap_host=?,imap_port=?,imap_ssl=?,smtp_host=?,smtp_port=?,smtp_ssl=?,username=?,auth_type=?,color=?,proxy=?,signature=?,signature_html=?,pw_enc=? WHERE id=?`,
			a.Name, a.Email, a.Provider, a.IMAPHost, a.IMAPPort, b2i(a.IMAPSSL), a.SMTPHost, a.SMTPPort, b2i(a.SMTPSSL),
			a.Username, a.AuthType, a.Color, a.Proxy, a.Signature, a.SignatureHTML, enc, a.ID)
		return err
	}
	_, err := s.db.Exec(`UPDATE accounts SET name=?,email=?,provider=?,imap_host=?,imap_port=?,imap_ssl=?,smtp_host=?,smtp_port=?,smtp_ssl=?,username=?,auth_type=?,color=?,proxy=?,signature=?,signature_html=? WHERE id=?`,
		a.Name, a.Email, a.Provider, a.IMAPHost, a.IMAPPort, b2i(a.IMAPSSL), a.SMTPHost, a.SMTPPort, b2i(a.SMTPSSL),
		a.Username, a.AuthType, a.Color, a.Proxy, a.Signature, a.SignatureHTML, a.ID)
	return err
}

// MarkAllSeen 按与列表相同的筛选条件，把匹配邮件全部标记为已读。
func (s *Store) MarkAllSeen(f MessageFilter) (int64, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.AccountID > 0 {
		where = append(where, "account_id=?")
		args = append(args, f.AccountID)
	}
	if f.OwnerUserID > 0 {
		where = append(where, "account_id IN (SELECT id FROM accounts WHERE user_id=?)")
		args = append(args, f.OwnerUserID)
	}
	if f.FolderID > 0 {
		where = append(where, "folder_id=?")
		args = append(args, f.FolderID)
	}
	if f.Search != "" {
		for _, w := range strings.Fields(cleanSearch(f.Search)) {
			like := "%" + w + "%"
			where = append(where, "(subject LIKE ? OR from_addr LIKE ? OR from_name LIKE ? OR snippet LIKE ? OR body_text LIKE ?)")
			args = append(args, like, like, like, like, like)
		}
	}
	if f.Label != "" {
		where = append(where, "labels LIKE ?")
		args = append(args, "%"+f.Label+"%")
	}
	if f.Starred {
		where = append(where, "starred=1")
	}
	if f.Contact != "" {
		like := "%" + f.Contact + "%"
		where = append(where, "(from_addr LIKE ? OR from_name LIKE ? OR to_addrs LIKE ?)")
		args = append(args, like, like, like)
	}
	switch f.Scope {
	case "inbox":
		where = append(where, "folder_id IN (SELECT id FROM folders WHERE special='inbox' OR lower(path)='inbox' OR lower(name)='inbox')")
	case "unread":
		where = append(where, "seen=0")
	case "starred":
		where = append(where, "starred=1")
	}
	res, err := s.db.Exec("UPDATE messages SET seen=1 WHERE "+strings.Join(where, " AND "), args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, _ = s.db.Exec(`UPDATE folders SET unread=(SELECT COUNT(*) FROM messages WHERE folder_id=folders.id AND seen=0)`)
	return n, nil
}

// SetAccountLastError 记录账号最近一次同步错误，供前端诊断展示。
func (s *Store) SetAccountLastError(accountID int64, msg string) error {
	if len(msg) > 500 {
		msg = msg[:500]
	}
	_, err := s.db.Exec(`UPDATE accounts SET last_error=? WHERE id=?`, msg, accountID)
	return err
}

// ClearAccountLastError 同步成功后清除错误标记。
func (s *Store) ClearAccountLastError(accountID int64) error {
	_, err := s.db.Exec(`UPDATE accounts SET last_error='' WHERE id=?`, accountID)
	return err
}

// Ping 检测数据库可用性。
func (s *Store) Ping() error { return s.db.Ping() }

// Checkpoint 定期截断 WAL，防止 WAL 文件在长时间运行后无限膨胀。
func (s *Store) Checkpoint() {
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
}

// SetUnread 把邮件标为未读。
func (s *Store) SetUnread(id int64) error {
	var folder int64
	_ = s.db.QueryRow(`SELECT COALESCE(folder_id,0) FROM messages WHERE id=?`, id).Scan(&folder)
	_, err := s.db.Exec(`UPDATE messages SET seen=0 WHERE id=?`, id)
	s.RecomputeUnread(folder)
	return err
}

// TrashMessage 删除邮件：优先移入「已删除/Trash」，无该文件夹则彻底删除并级联清理。
func (s *Store) TrashMessage(id int64) error {
	var acc, folder int64
	if err := s.db.QueryRow(`SELECT COALESCE(account_id,0),COALESCE(folder_id,0) FROM messages WHERE id=?`, id).Scan(&acc, &folder); err != nil {
		return err
	}
	var trash int64
	_ = s.db.QueryRow(`SELECT id FROM folders WHERE account_id=? AND (special='trash' OR lower(name) IN ('已删除','trash','deleted items','deleted')) ORDER BY id LIMIT 1`, acc).Scan(&trash)
	if trash > 0 && trash != folder {
		// 移入回收站：分配不冲突 UID + 同事务标记已读 + 重算未读
		return s.moveMessage(id, trash, true)
	}
	// 彻底删除：级联清理 fts/附件/备注
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	_, _ = tx.Exec(`DELETE FROM mail_fts WHERE rowid=?`, id)
	_, _ = tx.Exec(`DELETE FROM attachments WHERE message_id=?`, id)
	_, _ = tx.Exec(`DELETE FROM notes WHERE message_id=?`, id)
	_, err = tx.Exec(`DELETE FROM messages WHERE id=?`, id)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.RecomputeUnread(folder)
	return nil
}

// BackupTo 用 VACUUM INTO 生成一份一致性数据库快照。
func (s *Store) BackupTo(path string) error {
	p := strings.ReplaceAll(path, "'", "''")
	_, err := s.db.Exec("VACUUM INTO '" + p + "'")
	return err
}

// ---------- 会话持久化（重启不掉线） ----------

type SessionRec struct {
	Token    string
	UserID   int64
	Username string
	Exp      int64
}

func (s *Store) SaveSession(token string, uid int64, name string, exp int64) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO sessions(token,user_id,username,exp) VALUES(?,?,?,?)`, token, uid, name, exp)
	return err
}
func (s *Store) GetSession(token string) (*SessionRec, error) {
	r := &SessionRec{}
	err := s.db.QueryRow(`SELECT token,COALESCE(user_id,0),COALESCE(username,''),COALESCE(exp,0) FROM sessions WHERE token=?`, token).Scan(&r.Token, &r.UserID, &r.Username, &r.Exp)
	if err != nil {
		return nil, err
	}
	return r, nil
}
func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token=?`, token)
	return err
}
func (s *Store) CleanSessions(now int64) {
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE exp<?`, now)
}

func (s *Store) DeleteUserSessions(userID int64) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id=?`, userID)
	return err
}
