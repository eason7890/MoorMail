package store

// DedupeMessages 清理同一账号下 Message-ID 相同的重复邮件行（常见于 Gmail 的
// INBOX / [Gmail]/所有邮件 / [Gmail]/重要 等虚拟文件夹同时被同步）。
// 保留 id 最小（通常最早同步的 INBOX 副本），其余行及其 FTS/附件/备注一并删除。
func (s *Store) DedupeMessages() (int, error) {
	type grp struct {
		acc  int64
		mid  string
		keep int64
	}
	var groups []grp
	rows, err := s.db.Query(`SELECT account_id, message_id, MIN(id) FROM messages
WHERE COALESCE(message_id,'')<>'' GROUP BY account_id, message_id HAVING COUNT(*)>1`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var g grp
		if rows.Scan(&g.acc, &g.mid, &g.keep) == nil {
			groups = append(groups, g)
		}
	}
	rows.Close()
	if len(groups) == 0 {
		return 0, nil
	}

	deleted := 0
	for _, g := range groups {
		// 先收集待删除行（MaxOpenConns=1，不能边遍历边写库）。
		type victim struct {
			id     int64
			folder int64
		}
		var vs []victim
		vr, err := s.db.Query(`SELECT id, COALESCE(folder_id,0) FROM messages WHERE account_id=? AND message_id=? AND id<>?`, g.acc, g.mid, g.keep)
		if err != nil {
			continue
		}
		for vr.Next() {
			var v victim
			if vr.Scan(&v.id, &v.folder) == nil {
				vs = append(vs, v)
			}
		}
		vr.Close()
		if len(vs) == 0 {
			continue
		}
		tx, err := s.db.Begin()
		if err != nil {
			continue
		}
		ok := true
		folders := map[int64]bool{}
		for _, v := range vs {
			if _, e := tx.Exec(`DELETE FROM mail_fts WHERE rowid=?`, v.id); e != nil {
				ok = false
				break
			}
			_, _ = tx.Exec(`DELETE FROM attachments WHERE message_id=?`, v.id)
			_, _ = tx.Exec(`DELETE FROM notes WHERE message_id=?`, v.id)
			if _, e := tx.Exec(`DELETE FROM messages WHERE id=?`, v.id); e != nil {
				ok = false
				break
			}
			folders[v.folder] = true
			deleted++
		}
		if !ok {
			_ = tx.Rollback()
			continue
		}
		if e := tx.Commit(); e != nil {
			continue
		}
		for f := range folders {
			s.RecomputeUnread(f)
		}
	}
	return deleted, nil
}
