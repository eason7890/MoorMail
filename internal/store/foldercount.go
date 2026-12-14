package store

// CountFolderMessages 返回某文件夹本地实际入库的邮件数（用于检测远端已增长但本地未导全）。
func (s *Store) CountFolderMessages(folderID int64) int {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE folder_id=?`, folderID).Scan(&n); err != nil {
		return 0
	}
	return n
}
