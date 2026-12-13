package store

// migrateSettings 建立键值设置表（幂等），用于前端设置中心持久化运行期配置。
func (s *Store) migrateSettings() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL DEFAULT ''
)`)
	return err
}

// GetSettings 读取全部设置项。
func (s *Store) GetSettings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out, rows.Err()
}

// GetSetting 读取单个设置项（不存在返回空串）。
func (s *Store) GetSetting(key string) string {
	var v string
	_ = s.db.QueryRow(`SELECT COALESCE(value,'') FROM settings WHERE key=?`, key).Scan(&v)
	return v
}

// SetSettings 事务性写入/更新多个设置项。
func (s *Store) SetSettings(kv map[string]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for k, v := range kv {
		if _, e := stmt.Exec(k, v); e != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return e
		}
	}
	_ = stmt.Close()
	return tx.Commit()
}
