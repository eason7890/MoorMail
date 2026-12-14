package store

// MissingCIDAttachment 是缺 Content-ID 的附件记录（用于从原文回填）。
type MissingCIDAttachment struct {
	ID        int64
	MessageID int64
	Hash      string
	RawPath   string
}

// ListAttachmentsMissingCID 列出 cid 为空的图片类附件（附带邮件原文路径）。
func (s *Store) ListAttachmentsMissingCID(limit int) ([]MissingCIDAttachment, error) {
	if limit <= 0 {
		limit = 5000
	}
	rows, err := s.db.Query(`SELECT a.id, a.message_id, COALESCE(a.hash,''), COALESCE(m.raw_path,'')
FROM attachments a JOIN messages m ON m.id=a.message_id
WHERE (a.cid IS NULL OR a.cid='') AND COALESCE(m.raw_path,'')<>'' AND (a.content_type LIKE 'image/%' OR a.filename LIKE '%.png' OR a.filename LIKE '%.jpg' OR a.filename LIKE '%.jpeg' OR a.filename LIKE '%.gif' OR a.filename LIKE '%.webp')
ORDER BY a.message_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissingCIDAttachment
	for rows.Next() {
		var a MissingCIDAttachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.Hash, &a.RawPath); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAttachmentCID 回填附件 Content-ID。
func (s *Store) SetAttachmentCID(id int64, cid string) error {
	_, err := s.db.Exec(`UPDATE attachments SET cid=? WHERE id=?`, cid, id)
	return err
}
