package store

import (
	"fmt"
	"strings"
	"time"
)

// Rule 邮件过滤规则（Foxmail 风格「过滤器」）。
type Rule struct {
	ID        int64  `json:"id"`
	AccountID int64  `json:"accountId"` // 0 = 所有账号
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Field     string `json:"field"`  // from|subject|to|body
	Op        string `json:"op"`     // contains|equals|startswith
	Value     string `json:"value"`  // 匹配值
	Action    string `json:"action"` // label|star|read|move|delete
	ActionArg string `json:"actionArg"`
	CreatedAt int64  `json:"createdAt"`
}

// Draft 草稿 / 定时发送。
type Draft struct {
	ID          int64  `json:"id"`
	AccountID   int64  `json:"accountId"`
	ToAddrs     string `json:"toAddrs"`
	CcAddrs     string `json:"ccAddrs"`
	BccAddrs    string `json:"bccAddrs"`
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	BodyHTML    string `json:"bodyHtml"`
	Attachments string `json:"attachments"` // JSON 数组（占位，暂存路径）
	ScheduledAt int64  `json:"scheduledAt"` // 0=普通草稿，>0=定时发送时间
	Sent        int    `json:"sent"`        // 0=待发/草稿 1=已发 2=失败
	LastError   string `json:"lastError"`
	CreatedAt   int64  `json:"createdAt"`
}

// Template 邮件模板。
type Template struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	CreatedAt int64  `json:"createdAt"`
}

func (s *Store) migrateFeatures() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS rules (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER DEFAULT 0,
  name TEXT, enabled INTEGER DEFAULT 1,
  field TEXT, op TEXT, value TEXT,
  action TEXT, action_arg TEXT,
  created_at INTEGER
);
CREATE TABLE IF NOT EXISTS drafts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER,
  to_addrs TEXT, cc_addrs TEXT, bcc_addrs TEXT,
  subject TEXT, body TEXT, attachments TEXT,
  scheduled_at INTEGER DEFAULT 0,
  sent INTEGER DEFAULT 0,
  last_error TEXT,
  created_at INTEGER
);
CREATE TABLE IF NOT EXISTS sessions (
  token TEXT PRIMARY KEY, user_id INTEGER, username TEXT, exp INTEGER
);
CREATE TABLE IF NOT EXISTS templates (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT, subject TEXT, body TEXT,
  created_at INTEGER
);
`)
	if err != nil {
		return err
	}
	if err := s.ensureColumn("drafts", "body_html", "TEXT"); err != nil {
		return err
	}
	// 上次异常退出残留的「发送中」草稿，重置为失败以便用户可见并手动重试
	_, _ = s.db.Exec(`UPDATE drafts SET sent=2, last_error=? WHERE sent=3`, "服务重启中断，请手动重试")
	return nil
}

// ---------- 签名 ----------

func (s *Store) UpdateAccountSignature(id int64, sig string) error {
	_, err := s.db.Exec(`UPDATE accounts SET signature=? WHERE id=?`, sig, id)
	return err
}

// UpdateAccountSignatureFull 同时保存纯文本签名与含内嵌图片的 HTML 签名。
func (s *Store) UpdateAccountSignatureFull(id int64, sig, html string) error {
	_, err := s.db.Exec(`UPDATE accounts SET signature=?, signature_html=? WHERE id=?`, sig, html, id)
	return err
}

// ---------- 规则 ----------

func (s *Store) ListRules() ([]Rule, error) {
	rows, err := s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(name,''),COALESCE(enabled,1),COALESCE(field,''),COALESCE(op,''),COALESCE(value,''),COALESCE(action,''),COALESCE(action_arg,''),COALESCE(created_at,0) FROM rules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		var r Rule
		var en int
		if err := rows.Scan(&r.ID, &r.AccountID, &r.Name, &en, &r.Field, &r.Op, &r.Value, &r.Action, &r.ActionArg, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = en == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CreateRule(r *Rule) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO rules(account_id,name,enabled,field,op,value,action,action_arg,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		r.AccountID, r.Name, b2i(r.Enabled), r.Field, r.Op, r.Value, r.Action, r.ActionArg, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteRule(id int64) error {
	_, err := s.db.Exec(`DELETE FROM rules WHERE id=?`, id)
	return err
}

func (s *Store) rulesForAccount(accountID int64) ([]Rule, error) {
	rows, err := s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(name,''),COALESCE(enabled,1),COALESCE(field,''),COALESCE(op,''),COALESCE(value,''),COALESCE(action,''),COALESCE(action_arg,''),COALESCE(created_at,0) FROM rules WHERE (account_id=? OR account_id=0) AND enabled=1 ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		var r Rule
		var en int
		if err := rows.Scan(&r.ID, &r.AccountID, &r.Name, &en, &r.Field, &r.Op, &r.Value, &r.Action, &r.ActionArg, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = en == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func ruleMatch(hay, op, val string) bool {
	h := strings.ToLower(hay)
	v := strings.ToLower(val)
	if v == "" {
		return false
	}
	switch op {
	case "equals":
		return h == v
	case "startswith":
		return strings.HasPrefix(h, v)
	default:
		return strings.Contains(h, v)
	}
}

func (s *Store) folderIDByPath(accountID int64, pathOrName string) int64 {
	var id int64
	_ = s.db.QueryRow(`SELECT id FROM folders WHERE account_id=? AND (path=? OR name=?) ORDER BY id LIMIT 1`, accountID, pathOrName, pathOrName).Scan(&id)
	return id
}

// ApplyRules 在邮件入库后套用规则：打标签 / 星标 / 标记已读 / 移动 / 删除。
func (s *Store) ApplyRules(msgID, accountID int64, subject, from, to, body string) {
	rules, err := s.rulesForAccount(accountID)
	if err != nil || len(rules) == 0 {
		return
	}
	var addLabels []string
	starred := false
	markRead := false
	deleteMe := false
	moveTo := int64(0)
	for _, r := range rules {
		var hay string
		switch r.Field {
		case "from":
			hay = from
		case "to":
			hay = to
		case "body":
			hay = body
		default:
			hay = subject
		}
		if !ruleMatch(hay, r.Op, r.Value) {
			continue
		}
		switch r.Action {
		case "label":
			if strings.TrimSpace(r.ActionArg) != "" {
				addLabels = append(addLabels, strings.TrimSpace(r.ActionArg))
			}
		case "star":
			starred = true
		case "read":
			markRead = true
		case "delete":
			deleteMe = true
		case "move":
			if id := s.folderIDByPath(accountID, r.ActionArg); id > 0 {
				moveTo = id
			}
		}
	}
	if deleteMe {
		var folder int64
		_ = s.db.QueryRow(`SELECT COALESCE(folder_id,0) FROM messages WHERE id=?`, msgID).Scan(&folder)
		_, _ = s.db.Exec(`DELETE FROM mail_fts WHERE rowid=?`, msgID)
		_, _ = s.db.Exec(`DELETE FROM attachments WHERE message_id=?`, msgID)
		_, _ = s.db.Exec(`DELETE FROM notes WHERE message_id=?`, msgID)
		_, _ = s.db.Exec(`DELETE FROM messages WHERE id=?`, msgID)
		s.RecomputeUnread(folder)
		return
	}
	var curLabels string
	_ = s.db.QueryRow(`SELECT COALESCE(labels,'') FROM messages WHERE id=?`, msgID).Scan(&curLabels)
	if len(addLabels) > 0 {
		merged := mergeLabels(curLabels, addLabels)
		if merged != curLabels {
			_, _ = s.db.Exec(`UPDATE messages SET labels=? WHERE id=?`, merged, msgID)
		}
	}
	if moveTo > 0 {
		_ = s.MoveMessage(msgID, moveTo)
	}
	if starred {
		_, _ = s.db.Exec(`UPDATE messages SET starred=1 WHERE id=?`, msgID)
	}
	if markRead {
		_, _ = s.db.Exec(`UPDATE messages SET seen=1 WHERE id=?`, msgID)
	}
}

func mergeLabels(cur string, add []string) string {
	set := map[string]bool{}
	var order []string
	for _, p := range strings.Split(cur, ",") {
		p = strings.TrimSpace(p)
		if p != "" && !set[p] {
			set[p] = true
			order = append(order, p)
		}
	}
	for _, p := range add {
		if p != "" && !set[p] {
			set[p] = true
			order = append(order, p)
		}
	}
	return strings.Join(order, ",")
}

// ---------- 邮件标签 / 星标 ----------

func (s *Store) SetMessageLabels(id int64, labels string) error {
	_, err := s.db.Exec(`UPDATE messages SET labels=? WHERE id=?`, labels, id)
	return err
}

func (s *Store) SetMessageStar(id int64, starred bool) error {
	_, err := s.db.Exec(`UPDATE messages SET starred=? WHERE id=?`, b2i(starred), id)
	return err
}

// ---------- 模板 ----------

func (s *Store) ListTemplates() ([]Template, error) {
	rows, err := s.db.Query(`SELECT id,COALESCE(name,''),COALESCE(subject,''),COALESCE(body,''),COALESCE(created_at,0) FROM templates ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Template
	for rows.Next() {
		var t Template
		if err := rows.Scan(&t.ID, &t.Name, &t.Subject, &t.Body, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) CreateTemplate(t *Template) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO templates(name,subject,body,created_at) VALUES(?,?,?,?)`,
		t.Name, t.Subject, t.Body, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteTemplate(id int64) error {
	_, err := s.db.Exec(`DELETE FROM templates WHERE id=?`, id)
	return err
}

// ---------- 草稿 / 定时发送 ----------

func (s *Store) ListDrafts() ([]Draft, error) {
	rows, err := s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(to_addrs,''),COALESCE(cc_addrs,''),COALESCE(bcc_addrs,''),COALESCE(subject,''),COALESCE(body,''),COALESCE(body_html,''),COALESCE(attachments,''),COALESCE(scheduled_at,0),COALESCE(sent,0),COALESCE(last_error,''),COALESCE(created_at,0) FROM drafts WHERE sent IN (0,2) ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		var d Draft
		if err := rows.Scan(&d.ID, &d.AccountID, &d.ToAddrs, &d.CcAddrs, &d.BccAddrs, &d.Subject, &d.Body, &d.BodyHTML, &d.Attachments, &d.ScheduledAt, &d.Sent, &d.LastError, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) CreateDraft(d *Draft) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO drafts(account_id,to_addrs,cc_addrs,bcc_addrs,subject,body,body_html,attachments,scheduled_at,sent,last_error,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		d.AccountID, d.ToAddrs, d.CcAddrs, d.BccAddrs, d.Subject, d.Body, d.BodyHTML, d.Attachments, d.ScheduledAt, d.Sent, d.LastError, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) GetDraft(id int64) (*Draft, error) {
	d := &Draft{}
	err := s.db.QueryRow(`SELECT id,COALESCE(account_id,0),COALESCE(to_addrs,''),COALESCE(cc_addrs,''),COALESCE(bcc_addrs,''),COALESCE(subject,''),COALESCE(body,''),COALESCE(body_html,''),COALESCE(attachments,''),COALESCE(scheduled_at,0),COALESCE(sent,0),COALESCE(last_error,''),COALESCE(created_at,0) FROM drafts WHERE id=?`, id).
		Scan(&d.ID, &d.AccountID, &d.ToAddrs, &d.CcAddrs, &d.BccAddrs, &d.Subject, &d.Body, &d.BodyHTML, &d.Attachments, &d.ScheduledAt, &d.Sent, &d.LastError, &d.CreatedAt)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Store) DeleteDraft(id int64) error {
	_, err := s.db.Exec(`DELETE FROM drafts WHERE id=?`, id)
	return err
}

func (s *Store) DueDrafts(now int64) ([]Draft, error) {
	rows, err := s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(to_addrs,''),COALESCE(cc_addrs,''),COALESCE(bcc_addrs,''),COALESCE(subject,''),COALESCE(body,''),COALESCE(body_html,''),COALESCE(attachments,''),COALESCE(scheduled_at,0),COALESCE(sent,0),COALESCE(last_error,''),COALESCE(created_at,0) FROM drafts WHERE sent=0 AND scheduled_at>0 AND scheduled_at<=? ORDER BY id`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		var d Draft
		if err := rows.Scan(&d.ID, &d.AccountID, &d.ToAddrs, &d.CcAddrs, &d.BccAddrs, &d.Subject, &d.Body, &d.BodyHTML, &d.Attachments, &d.ScheduledAt, &d.Sent, &d.LastError, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// UpdateDraft 更新草稿内容（PUT /api/drafts/{id}）。
func (s *Store) UpdateDraft(id int64, d *Draft) error {
	res, err := s.db.Exec(`UPDATE drafts SET account_id=?,to_addrs=?,cc_addrs=?,bcc_addrs=?,subject=?,body=?,body_html=?,attachments=?,scheduled_at=?,sent=0,last_error='' WHERE id=? AND sent IN (0,2)`,
		d.AccountID, d.ToAddrs, d.CcAddrs, d.BccAddrs, d.Subject, d.Body, d.BodyHTML, d.Attachments, d.ScheduledAt, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("草稿正在发送或已发送，无法修改")
	}
	return nil
}

// ClaimDraft 原子抢占：仅当 sent IN (0,2) 才置为 3(发送中)，防止并发重复发送。
func (s *Store) ClaimDraft(id int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE drafts SET sent=3 WHERE id=? AND sent IN (0,2)`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) MarkDraftResult(id int64, sent int, errMsg string) error {
	_, err := s.db.Exec(`UPDATE drafts SET sent=?, last_error=? WHERE id=?`, sent, errMsg, id)
	return err
}
