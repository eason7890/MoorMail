package store

import (
	"strings"
	"unicode/utf8"
)

// migrateSearch 建立 FTS5 全文索引表（trigram 支持中文子串）。
func (s *Store) migrateSearch() error {
	_, err := s.db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS mail_fts USING fts5(subject, from_text, body, tokenize='trigram')`)
	return err
}

func (s *Store) ftsUpsert(id int64, subject, from, body string) {
	_, _ = s.db.Exec(`DELETE FROM mail_fts WHERE rowid=?`, id)
	_, _ = s.db.Exec(`INSERT INTO mail_fts(rowid,subject,from_text,body) VALUES(?,?,?,?)`, id, subject, from, body)
}

// ReindexFTSIfEmpty 首次启动或索引为空时，从 messages(+notes) 表重建全量索引。
// 注意：MaxOpenConns(1) 下不能边遍历 rows 边写库，必须先把记录读入内存、关闭 rows，再批量事务写入。
func (s *Store) ReindexFTSIfEmpty() {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM mail_fts`).Scan(&n); err != nil || n > 0 {
		return
	}
	var mc int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&mc); err != nil || mc == 0 {
		return
	}
	type rec struct {
		id                  int64
		subject, from, body string
	}
	rows, err := s.db.Query(`SELECT m.id,COALESCE(m.subject,''),` +
		`COALESCE(m.from_name,'')||' '||COALESCE(m.from_addr,'')||' '||COALESCE(m.to_addrs,''),` +
		`COALESCE(m.body_text,'')||' '||COALESCE(n.body,'') ` +
		`FROM messages m LEFT JOIN notes n ON n.message_id=m.id`)
	if err != nil {
		return
	}
	var list []rec
	for rows.Next() {
		var r rec
		if rows.Scan(&r.id, &r.subject, &r.from, &r.body) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	if len(list) == 0 {
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	stmt, err := tx.Prepare(`INSERT INTO mail_fts(rowid,subject,from_text,body) VALUES(?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	for _, r := range list {
		_, _ = stmt.Exec(r.id, r.subject, r.from, r.body)
	}
	_ = stmt.Close()
	_ = tx.Commit()
}

// cleanSearch 去除查询中的标点符号并整理空格，供 FTS 与 LIKE 复用。
func cleanSearch(q string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '"', '\'', '*', '(', ')', ':', '-', '+', '{', '}', '[', ']', '^', '~', ',', '.', '!', '?', ';', '/', '\\':
			return ' '
		}
		return r
	}, q)
	return strings.Join(strings.Fields(cleaned), " ")
}

// ftsQuery 清洗用户输入，返回 FTS5 查询；过短（<3 字）时返回 ok=false 走 LIKE 兜底。
// 清洗标点后再判断长度；多关键词拆成多个短语用 AND 连接（比整句精确短语更实用）。
func ftsQuery(q string) (string, bool) {
	q = strings.TrimSpace(q)
	if q == "" {
		return "", false
	}
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '"', '\'', '*', '(', ')', ':', '-', '+', '{', '}', '[', ']', '^', '~', ',', '.', '!', '?', ';', '/', '\\':
			return ' '
		}
		return r
	}, q)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if utf8.RuneCountInString(cleaned) < 3 {
		return "", false
	}
	words := strings.Fields(cleaned)
	parts := make([]string, 0, len(words))
	for _, p := range words {
		if utf8.RuneCountInString(p) < 3 {
			// 含短词无法用 trigram，整体回退 LIKE，保证所有关键词都生效
			return "", false
		}
		parts = append(parts, `"`+p+`"`)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " "), true
}
