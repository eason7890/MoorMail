package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// EnsureContactAuto 若 email 不存在则自动插入一条来源为 auto 的联系人。
func (s *Store) EnsureContactAuto(name, email string) (bool, error) {
	return s.EnsureContact(name, email, "auto")
}

// EnsureContact 按邮箱去重插入联系人，source 可指定 auto/import 等。
func (s *Store) EnsureContact(name, email, source string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") {
		return false, nil
	}
	var id int64
	err := s.db.QueryRow(`SELECT id FROM contacts WHERE lower(email)=? LIMIT 1`, email).Scan(&id)
	if err == nil {
		return false, nil
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	if source == "" {
		source = "auto"
	}
	_, err = s.db.Exec(`INSERT INTO contacts(account_id,name,email,phone,org,note,source) VALUES(0,?,?,'','','',?)`, name, email, source)
	return err == nil, err
}

// AddContactsFromList 批量导入联系人（CSV/vCard），返回新增数量。
func (s *Store) AddContactsFromList(list []Contact) (int, error) {
	added := 0
	for _, c := range list {
		src := c.Source
		if src == "" {
			src = "import"
		}
		if ok, err := s.EnsureContact(c.Name, c.Email, src); err == nil && ok {
			added++
		}
	}
	return added, nil
}

// BatchMessages 在单个事务中批量处理邮件，并重算受影响文件夹未读数。
func (s *Store) BatchMessages(ids []int64, action, arg string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	affectedFolders := map[int64]bool{}
	affected := 0
	for _, id := range ids {
		var folderID, accountID int64
		if err := tx.QueryRow(`SELECT folder_id,account_id FROM messages WHERE id=?`, id).Scan(&folderID, &accountID); err != nil {
			continue
		}
		affectedFolders[folderID] = true
		switch action {
		case "read":
			_, err = tx.Exec(`UPDATE messages SET seen=1 WHERE id=?`, id)
		case "unread":
			_, err = tx.Exec(`UPDATE messages SET seen=0 WHERE id=?`, id)
		case "star":
			_, err = tx.Exec(`UPDATE messages SET starred=1 WHERE id=?`, id)
		case "unstar":
			_, err = tx.Exec(`UPDATE messages SET starred=0 WHERE id=?`, id)
		case "label":
			_, err = tx.Exec(`UPDATE messages SET labels=? WHERE id=?`, arg, id)
		case "delete":
			var trash int64
			_ = tx.QueryRow(`SELECT id FROM folders WHERE account_id=? AND (special='trash' OR name LIKE '%已删除%' OR lower(path) LIKE '%trash%') LIMIT 1`, accountID).Scan(&trash)
			if trash == 0 || trash == folderID {
				_, err = tx.Exec(`DELETE FROM messages WHERE id=?`, id)
			} else {
				nu, e := s.localUID(tx, trash)
				if e != nil {
					err = e
				} else {
					_, err = tx.Exec(`UPDATE messages SET folder_id=?, uid=?, seen=1 WHERE id=?`, trash, nu, id)
					affectedFolders[trash] = true
				}
			}
		case "move":
			fid := int64(0)
			fmt.Sscanf(arg, "%d", &fid)
			if fid > 0 && fid != folderID {
				nu, e := s.localUID(tx, fid)
				if e != nil {
					err = e
				} else {
					_, err = tx.Exec(`UPDATE messages SET folder_id=?, uid=? WHERE id=?`, fid, nu, id)
					affectedFolders[fid] = true
				}
			}
		default:
			err = fmt.Errorf("未知批量操作: %s", action)
		}
		if err != nil {
			_ = tx.Rollback()
			return 0, err
		}
		affected++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	for fid := range affectedFolders {
		s.RecomputeUnread(fid)
	}
	return affected, nil
}
