package store

// NextAccountSortOrder 返回该用户下一个账号排序值（末尾追加）。
func (s *Store) NextAccountSortOrder(userID int64) int {
	var n int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort_order),0)+1 FROM accounts WHERE user_id=?`, userID).Scan(&n)
	if n <= 0 {
		n = 1
	}
	return n
}

// UpdateAccountSortOrder 按给定 id 顺序重写 sort_order（事务）。
func (s *Store) UpdateAccountSortOrder(ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for i, id := range ids {
		if _, e := tx.Exec(`UPDATE accounts SET sort_order=? WHERE id=?`, i, id); e != nil {
			_ = tx.Rollback()
			return e
		}
	}
	return tx.Commit()
}
