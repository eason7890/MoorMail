package store

// MessageExistsByMessageID 判断某账号下是否已存在相同 Message-ID 的邮件（用于 HTTP API 拉取去重）。
func (s *Store) MessageExistsByMessageID(accountID int64, messageID string) bool {
	if messageID == "" {
		return false
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE account_id=? AND message_id=?`, accountID, messageID).Scan(&n); err != nil {
		return false
	}
	return n > 0
}
