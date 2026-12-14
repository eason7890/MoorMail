package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type User struct {
	ID           int64
	Username     string
	PasswordHash string
	CreatedAt    int64
	TOTPSecret   string
	TOTPEnabled  bool
}

type Account struct {
	ID            int64  `json:"id"`
	UserID        int64  `json:"-"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Provider      string `json:"provider"`
	IMAPHost      string `json:"imapHost"`
	IMAPPort      int    `json:"imapPort"`
	IMAPSSL       bool   `json:"imapSSL"`
	SMTPHost      string `json:"smtpHost"`
	SMTPPort      int    `json:"smtpPort"`
	SMTPSSL       bool   `json:"smtpSSL"`
	Username      string `json:"username"`
	AuthType      string `json:"authType"`
	Color         string `json:"color"`
	Proxy         string `json:"proxy"`
	Signature     string `json:"signature"`
	SignatureHTML string `json:"signatureHtml"`
	PasswordEnc   string `json:"-"`
	AccessToken   string `json:"-"`
	RefreshToken  string `json:"-"`
	TokenExpiry   int64  `json:"-"`
	CreatedAt     int64  `json:"createdAt"`
	Unread        int    `json:"unread"`
}

type Folder struct {
	ID           int64  `json:"id"`
	AccountID    int64  `json:"accountId"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	Special      string `json:"special"`
	Unread       int    `json:"unread"`
	Total        int    `json:"total"`
	UIDValidity  uint32 `json:"-"`
	LastUID      uint32 `json:"-"`
	LastSyncedAt int64  `json:"lastSyncedAt"`
}

type Attachment struct {
	ID          int64  `json:"id"`
	MessageID   int64  `json:"messageId"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	Path        string `json:"-"`
	Hash        string `json:"hash"`
	CID         string `json:"cid"`
}

type Message struct {
	ID          int64        `json:"id"`
	AccountID   int64        `json:"accountId"`
	FolderID    int64        `json:"folderId"`
	UID         uint32       `json:"uid"`
	MessageID   string       `json:"messageId"`
	Subject     string       `json:"subject"`
	FromName    string       `json:"fromName"`
	FromAddr    string       `json:"fromAddr"`
	ToAddrs     string       `json:"toAddrs"`
	CcAddrs     string       `json:"ccAddrs"`
	Date        int64        `json:"date"`
	Flags       string       `json:"flags"`
	Size        int64        `json:"size"`
	Snippet     string       `json:"snippet"`
	BodyText    string       `json:"bodyText,omitempty"`
	BodyHTML    string       `json:"bodyHtml,omitempty"`
	RawPath     string       `json:"rawPath,omitempty"`
	ThreadID    int64        `json:"threadId"`
	Note        string       `json:"note"`
	InReplyTo   string       `json:"-"`
	Refs        string       `json:"-"`
	HasAttach   bool         `json:"hasAttach"`
	Seen        bool         `json:"seen"`
	Starred     bool         `json:"starred"`
	Labels      string       `json:"labels"`
	CreatedAt   int64        `json:"createdAt"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

type Contact struct {
	ID        int64  `json:"id"`
	AccountID int64  `json:"accountId"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	Org       string `json:"org"`
	Note      string `json:"note"`
	Source    string `json:"source"`
}

type Store struct {
	db     *sql.DB
	Cipher *Cipher
}

func Open(path, masterKey string) (*Store, error) {
	applyPendingRestore(path)
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, Cipher: NewCipher(masterKey)}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	// 旧库兼容：把绝对路径迁移为相对 DataDir 的路径，便于数据目录整体迁移。
	dataDir := filepath.Dir(path)
	prefix := len(dataDir) + 2
	_, _ = db.Exec(`UPDATE attachments SET path=substr(path,?) WHERE path LIKE ?||'/%'`, prefix, dataDir)
	_, _ = db.Exec(`UPDATE messages SET raw_path=substr(raw_path,?) WHERE raw_path LIKE ?||'/%'`, prefix, dataDir)
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT UNIQUE NOT NULL,
  pw_hash TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS accounts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  email TEXT NOT NULL,
  provider TEXT,
  imap_host TEXT, imap_port INTEGER, imap_ssl INTEGER,
  smtp_host TEXT, smtp_port INTEGER, smtp_ssl INTEGER,
  username TEXT,
  pw_enc TEXT,
  auth_type TEXT DEFAULT 'basic',
  color TEXT,
  access_token TEXT, refresh_token TEXT, token_expiry INTEGER,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS folders (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  path TEXT NOT NULL,
  special TEXT,
  unread INTEGER DEFAULT 0,
  total INTEGER DEFAULT 0,
  uidvalidity INTEGER DEFAULT 0,
  last_uid INTEGER DEFAULT 0,
  last_synced_at INTEGER DEFAULT 0,
  UNIQUE(account_id, path)
);
CREATE TABLE IF NOT EXISTS messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER NOT NULL,
  folder_id INTEGER NOT NULL,
  uid INTEGER,
  message_id TEXT,
  subject TEXT,
  from_name TEXT,
  from_addr TEXT,
  to_addrs TEXT,
  cc_addrs TEXT,
  date INTEGER,
  flags TEXT,
  size INTEGER,
  snippet TEXT,
  body_text TEXT,
  body_html TEXT,
  has_attach INTEGER DEFAULT 0,
  seen INTEGER DEFAULT 0,
  created_at INTEGER NOT NULL,
  UNIQUE(account_id, folder_id, uid)
);
CREATE INDEX IF NOT EXISTS idx_msg_folder ON messages(account_id, folder_id, date DESC);
CREATE INDEX IF NOT EXISTS idx_msg_date ON messages(date DESC);
CREATE INDEX IF NOT EXISTS idx_msg_msgid ON messages(account_id, message_id);
CREATE INDEX IF NOT EXISTS idx_msg_acc_date ON messages(account_id, date DESC);
CREATE INDEX IF NOT EXISTS idx_msg_seen_date ON messages(seen, date DESC);
CREATE INDEX IF NOT EXISTS idx_msg_hasattach_date ON messages(has_attach, date DESC);
CREATE TABLE IF NOT EXISTS attachments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id INTEGER NOT NULL,
  filename TEXT,
  content_type TEXT,
  size INTEGER,
  path TEXT
);
CREATE INDEX IF NOT EXISTS idx_att_msg ON attachments(message_id);
CREATE TABLE IF NOT EXISTS contacts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER,
  name TEXT, email TEXT, phone TEXT, org TEXT, note TEXT, source TEXT
);
`)
	if err != nil {
		return err
	}
	for _, c := range []struct{ table, col, typ string }{
		{"accounts", "proxy", "TEXT"},
		{"accounts", "signature", "TEXT"},
		{"accounts", "signature_html", "TEXT"},
		{"accounts", "last_error", "TEXT"},
		{"accounts", "sort_order", "INTEGER DEFAULT 0"},
		{"messages", "labels", "TEXT"},
		{"messages", "starred", "INTEGER DEFAULT 0"},
		{"messages", "raw_path", "TEXT"},
		{"attachments", "hash", "TEXT"},
		{"attachments", "cid", "TEXT"},
		{"users", "totp_secret", "TEXT"},
		{"users", "totp_enabled", "INTEGER DEFAULT 0"},
	} {
		if err := s.ensureColumn(c.table, c.col, c.typ); err != nil {
			return err
		}
	}
	// starred 列由 ensureColumn 后补，索引须在其后建立（旧库升级兼容）。
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_msg_starred_date ON messages(starred, date DESC)`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_att_hash ON attachments(hash)`)
	if err := s.migrateSearch(); err != nil {
		return err
	}
	if err := s.migrateP1(); err != nil {
		return err
	}
	if err := s.migrateIMAPQueue(); err != nil {
		return err
	}
	if err := s.migrateSettings(); err != nil {
		return err
	}
	if err := s.migrateNotify(); err != nil {
		return err
	}
	s.BackfillThreads()
	s.ReindexFTSIfEmpty()
	if err := s.migrateFeatures(); err != nil {
		return err
	}
	// 清理跨文件夹重复（Gmail 虚拟文件夹导致），幂等。
	_, _ = s.DedupeMessages()
	// 清理历史邮件摘要中残留的 CSS/注释，幂等。
	_, _ = s.CleanMessageTextNoise()
	return nil
}

// ensureColumn 若列不存在则新增（用于平滑升级旧数据库）。
func (s *Store) ensureColumn(table, col, typ string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == col {
			return nil
		}
	}
	_, err = s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + col + ` ` + typ)
	return err
}

// ---------- users ----------

func (s *Store) CountUsers() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) EnsureAdmin(username, passwordHash string) error {
	n, err := s.CountUsers()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err = s.db.Exec(`INSERT INTO users(username,pw_hash,created_at) VALUES(?,?,?)`,
		username, passwordHash, time.Now().Unix())
	return err
}

func (s *Store) GetUserByUsername(username string) (*User, error) {
	u := &User{}
	var totpEnabled int
	err := s.db.QueryRow(`SELECT id,username,pw_hash,created_at,COALESCE(totp_secret,''),COALESCE(totp_enabled,0) FROM users WHERE username=?`, username).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.TOTPSecret, &totpEnabled)
	u.TOTPEnabled = totpEnabled == 1
	u.TOTPSecret = s.Cipher.DecryptOrRaw(u.TOTPSecret)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) UpdateUserPassword(id int64, hash string) error {
	_, err := s.db.Exec(`UPDATE users SET pw_hash=? WHERE id=?`, hash, id)
	return err
}

// ErrUsernameTaken 表示目标用户名已被其他用户占用。
var ErrUsernameTaken = errors.New("用户名已被占用")

// UpdateUsername 修改指定用户的用户名（需保证唯一）。
func (s *Store) UpdateUsername(id int64, newName string) error {
	var cnt int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE username=? AND id<>?`, newName, id).Scan(&cnt); err != nil {
		return err
	}
	if cnt > 0 {
		return ErrUsernameTaken
	}
	_, err := s.db.Exec(`UPDATE users SET username=? WHERE id=?`, newName, id)
	return err
}

// ResetAdmin 将指定用户名的密码重置为给定哈希，并清除两步验证；
// 若该用户不存在则创建一个新的管理员账号。
func (s *Store) ResetAdmin(username, passwordHash string) error {
	res, err := s.db.Exec(`UPDATE users SET pw_hash=?, totp_enabled=0, totp_secret='' WHERE username=?`, passwordHash, username)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = s.db.Exec(`INSERT INTO users(username,pw_hash,created_at) VALUES(?,?,?)`, username, passwordHash, time.Now().Unix())
	}
	return err
}

// ---------- accounts ----------

func (s *Store) CreateAccount(a *Account, plainPassword string) (int64, error) {
	enc, err := s.Cipher.Encrypt(plainPassword)
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`INSERT INTO accounts
(user_id,name,email,provider,imap_host,imap_port,imap_ssl,smtp_host,smtp_port,smtp_ssl,username,pw_enc,auth_type,color,created_at,proxy,sort_order)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.UserID, a.Name, a.Email, a.Provider, a.IMAPHost, a.IMAPPort, b2i(a.IMAPSSL),
		a.SMTPHost, a.SMTPPort, b2i(a.SMTPSSL), a.Username, enc, a.AuthType, a.Color, time.Now().Unix(), a.Proxy, s.NextAccountSortOrder(a.UserID))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const accCols = `id,user_id,name,email,provider,imap_host,imap_port,imap_ssl,smtp_host,smtp_port,smtp_ssl,username,pw_enc,auth_type,color,access_token,refresh_token,token_expiry,created_at,proxy,signature,signature_html`

func (s *Store) scanAccount(sc interface{ Scan(...any) error }) (*Account, error) {
	a := &Account{}
	var imapSSL, smtpSSL int
	var prov, host1, host2, user, enc, auth, color, at, rt, proxy, sig, sigHTML sql.NullString
	var tp sql.NullInt64
	err := sc.Scan(&a.ID, &a.UserID, &a.Name, &a.Email, &prov, &host1, &a.IMAPPort, &imapSSL,
		&host2, &a.SMTPPort, &smtpSSL, &user, &enc, &auth, &color, &at, &rt, &tp, &a.CreatedAt, &proxy, &sig, &sigHTML)
	if err != nil {
		return nil, err
	}
	a.Provider = prov.String
	a.IMAPHost = host1.String
	a.SMTPHost = host2.String
	a.Username = user.String
	a.PasswordEnc = enc.String
	a.AuthType = auth.String
	a.Color = color.String
	a.AccessToken = s.Cipher.DecryptOrRaw(at.String)
	a.RefreshToken = s.Cipher.DecryptOrRaw(rt.String)
	a.TokenExpiry = tp.Int64
	a.Proxy = proxy.String
	a.Signature = sig.String
	a.SignatureHTML = sigHTML.String
	a.IMAPSSL = imapSSL == 1
	a.SMTPSSL = smtpSSL == 1
	return a, nil
}

func (s *Store) ListAccounts(userID int64) ([]Account, error) {
	rows, err := s.db.Query(`SELECT `+accCols+` FROM accounts WHERE user_id=? ORDER BY sort_order, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := s.scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	for i := range out {
		_ = s.db.QueryRow(`SELECT COALESCE(SUM(unread),0) FROM folders WHERE account_id=?`, out[i].ID).Scan(&out[i].Unread)
	}
	return out, rows.Err()
}

func (s *Store) GetAccount(id int64) (*Account, error) {
	row := s.db.QueryRow(`SELECT `+accCols+` FROM accounts WHERE id=?`, id)
	return s.scanAccount(row)
}

func (s *Store) ListAllAccounts() ([]Account, error) {
	rows, err := s.db.Query(`SELECT ` + accCols + ` FROM accounts ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := s.scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAccount(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmts := []string{
		`DELETE FROM mail_fts WHERE rowid IN (SELECT id FROM messages WHERE account_id=?)`,
		`DELETE FROM attachments WHERE message_id IN (SELECT id FROM messages WHERE account_id=?)`,
		`DELETE FROM notes WHERE message_id IN (SELECT id FROM messages WHERE account_id=?)`,
		`DELETE FROM messages WHERE account_id=?`,
		`DELETE FROM imap_sync_queue WHERE account_id=?`,
		`DELETE FROM drafts WHERE account_id=?`,
		`DELETE FROM contacts WHERE account_id=?`,
		`DELETE FROM folders WHERE account_id=?`,
		`DELETE FROM accounts WHERE id=?`,
	}
	for _, q := range stmts {
		if _, e := tx.Exec(q, id); e != nil {
			_ = tx.Rollback()
			return e
		}
	}
	return tx.Commit()
}
func (s *Store) UpdateAccountTokens(id int64, access, refresh string, expiry int64) error {
	encA, err := s.Cipher.Encrypt(access)
	if err != nil {
		return err
	}
	encR, err := s.Cipher.Encrypt(refresh)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE accounts SET access_token=?,refresh_token=?,token_expiry=? WHERE id=?`, encA, encR, expiry, id)
	return err
}

// ---------- folders ----------

func (s *Store) UpsertFolder(f *Folder) (int64, error) {
	_, err := s.db.Exec(`INSERT INTO folders(account_id,name,path,special,uidvalidity,last_synced_at)
VALUES(?,?,?,?,?,?)
ON CONFLICT(account_id,path) DO UPDATE SET name=excluded.name, special=excluded.special`,
		f.AccountID, f.Name, f.Path, f.Special, f.UIDValidity, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM folders WHERE account_id=? AND path=?`, f.AccountID, f.Path).Scan(&id)
	return id, err
}

func (s *Store) GetFolder(id int64) (*Folder, error) {
	f := &Folder{}
	err := s.db.QueryRow(`SELECT id,account_id,name,path,special,unread,total,uidvalidity,last_uid,last_synced_at FROM folders WHERE id=?`, id).
		Scan(&f.ID, &f.AccountID, &f.Name, &f.Path, &f.Special, &f.Unread, &f.Total, &f.UIDValidity, &f.LastUID, &f.LastSyncedAt)
	return f, err
}

func (s *Store) ListFolders(accountID int64) ([]Folder, error) {
	rows, err := s.db.Query(`SELECT id,account_id,name,path,special,unread,total,uidvalidity,last_uid,last_synced_at FROM folders WHERE account_id=? ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.AccountID, &f.Name, &f.Path, &f.Special, &f.Unread, &f.Total, &f.UIDValidity, &f.LastUID, &f.LastSyncedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) UpdateFolderSync(id int64, uidValidity, lastUID uint32, total int) error {
	_, err := s.db.Exec(`UPDATE folders SET uidvalidity=?,last_uid=?,total=?,last_synced_at=? WHERE id=?`,
		uidValidity, lastUID, total, time.Now().Unix(), id)
	return err
}

func (s *Store) RecomputeUnread(folderID int64) {
	_, _ = s.db.Exec(`UPDATE folders SET unread=(SELECT COUNT(*) FROM messages WHERE folder_id=? AND seen=0), total=(SELECT COUNT(*) FROM messages WHERE folder_id=?) WHERE id=?`, folderID, folderID, folderID)
}

// ---------- messages ----------

func (s *Store) InsertMessage(m *Message) (int64, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO messages
(account_id,folder_id,uid,message_id,subject,from_name,from_addr,to_addrs,cc_addrs,date,flags,size,snippet,body_text,body_html,has_attach,seen,created_at,labels,starred,raw_path)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.AccountID, m.FolderID, m.UID, m.MessageID, m.Subject, m.FromName, m.FromAddr, m.ToAddrs, m.CcAddrs,
		m.Date, m.Flags, m.Size, m.Snippet, m.BodyText, m.BodyHTML, b2i(m.HasAttach), b2i(m.Seen), time.Now().Unix(), m.Labels, b2i(m.Starred), m.RawPath)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return 0, nil
	}
	id, _ := res.LastInsertId()
	s.ftsUpsert(id, m.Subject, m.FromName+" "+m.FromAddr+" "+m.ToAddrs, m.BodyText)
	return id, nil
}

func (s *Store) AddAttachment(a *Attachment) error {
	_, err := s.db.Exec(`INSERT INTO attachments(message_id,filename,content_type,size,path,hash,cid) VALUES(?,?,?,?,?,?,?)`,
		a.MessageID, a.Filename, a.ContentType, a.Size, a.Path, a.Hash, a.CID)
	return err
}

type MessageFilter struct {
	AccountID     int64
	FolderID      int64
	OwnerUserID   int64
	Search        string
	Label         string
	Starred       bool
	Contact       string
	Scope         string
	Limit         int
	Offset        int
	FromSearch    string
	HasAttachOnly bool
	UnreadOnly    bool
	StarredOnly   bool
}

func (s *Store) ListMessages(f MessageFilter) ([]Message, int, error) {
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
		if fts, ok := ftsQuery(f.Search); ok {
			where = append(where, "id IN (SELECT rowid FROM mail_fts WHERE mail_fts MATCH ?)")
			args = append(args, fts)
		} else {
			for _, w := range strings.Fields(cleanSearch(f.Search)) {
				like := "%" + w + "%"
				where = append(where, "(subject LIKE ? OR from_addr LIKE ? OR from_name LIKE ? OR snippet LIKE ? OR body_text LIKE ?)")
				args = append(args, like, like, like, like, like)
			}
		}
	}
	if f.Label != "" {
		where = append(where, "labels LIKE ?")
		args = append(args, "%"+f.Label+"%")
	}
	if f.Starred {
		where = append(where, "starred=1")
	}
	if f.FromSearch != "" {
		like := "%" + f.FromSearch + "%"
		where = append(where, "(from_addr LIKE ? OR from_name LIKE ?)")
		args = append(args, like, like)
	}
	if f.HasAttachOnly {
		where = append(where, "has_attach=1")
	}
	if f.UnreadOnly {
		where = append(where, "seen=0")
	}
	if f.StarredOnly {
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
	cond := strings.Join(where, " AND ")
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	var total int
	var rows *sql.Rows
	var err error
	if f.FolderID > 0 {
		if err = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE `+cond, args...).Scan(&total); err != nil {
			return nil, 0, err
		}
		args2 := append(append([]any{}, args...), limit, f.Offset)
		rows, err = s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(folder_id,0),COALESCE(uid,0),COALESCE(message_id,''),COALESCE(subject,''),COALESCE(from_name,''),COALESCE(from_addr,''),COALESCE(to_addrs,''),COALESCE(cc_addrs,''),COALESCE(date,0),COALESCE(flags,''),COALESCE(size,0),COALESCE(snippet,''),COALESCE(has_attach,0),COALESCE(seen,0),COALESCE(created_at,0),COALESCE(labels,''),COALESCE(starred,0)
FROM messages WHERE `+cond+` ORDER BY date DESC, id DESC LIMIT ? OFFSET ?`, args2...)
	} else {
		// 聚合视图（未指定 folder）按账号+Message-ID 去重：Gmail 的 INBOX 与 [Gmail]/所有邮件
		// 会把同一封邮件存成多行，这里只保留每组最小 id 一行，避免列表/会话出现重复。
		dedup := `COALESCE(account_id,0)||'|'||COALESCE(NULLIF(message_id,''), CAST(id AS TEXT))`
		if err = s.db.QueryRow(`SELECT COUNT(*) FROM (SELECT MIN(id) FROM messages WHERE `+cond+` GROUP BY `+dedup+`)`, args...).Scan(&total); err != nil {
			return nil, 0, err
		}
		args2 := append(append([]any{}, args...), args...)
		args2 = append(args2, limit, f.Offset)
		rows, err = s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(folder_id,0),COALESCE(uid,0),COALESCE(message_id,''),COALESCE(subject,''),COALESCE(from_name,''),COALESCE(from_addr,''),COALESCE(to_addrs,''),COALESCE(cc_addrs,''),COALESCE(date,0),COALESCE(flags,''),COALESCE(size,0),COALESCE(snippet,''),COALESCE(has_attach,0),COALESCE(seen,0),COALESCE(created_at,0),COALESCE(labels,''),COALESCE(starred,0)
FROM messages WHERE `+cond+` AND id IN (SELECT MIN(id) FROM messages WHERE `+cond+` GROUP BY `+dedup+`) ORDER BY date DESC, id DESC LIMIT ? OFFSET ?`, args2...)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var hasAtt, seen, starred int
		if err := rows.Scan(&m.ID, &m.AccountID, &m.FolderID, &m.UID, &m.MessageID, &m.Subject, &m.FromName, &m.FromAddr, &m.ToAddrs, &m.CcAddrs, &m.Date, &m.Flags, &m.Size, &m.Snippet, &hasAtt, &seen, &m.CreatedAt, &m.Labels, &starred); err != nil {
			return nil, 0, err
		}
		m.HasAttach = hasAtt == 1
		m.Seen = seen == 1
		m.Starred = starred == 1
		out = append(out, m)
	}
	return out, total, rows.Err()
}

func (s *Store) GetMessage(id int64) (*Message, error) {
	m := &Message{}
	var hasAtt, seen, starred int
	err := s.db.QueryRow(`SELECT id,COALESCE(account_id,0),COALESCE(folder_id,0),COALESCE(uid,0),COALESCE(message_id,''),COALESCE(subject,''),COALESCE(from_name,''),COALESCE(from_addr,''),COALESCE(to_addrs,''),COALESCE(cc_addrs,''),COALESCE(date,0),COALESCE(flags,''),COALESCE(size,0),COALESCE(snippet,''),COALESCE(body_text,''),COALESCE(body_html,''),COALESCE(has_attach,0),COALESCE(seen,0),COALESCE(created_at,0),COALESCE(labels,''),COALESCE(starred,0),COALESCE(raw_path,''),COALESCE(thread_id,0)
FROM messages WHERE id=?`, id).Scan(&m.ID, &m.AccountID, &m.FolderID, &m.UID, &m.MessageID, &m.Subject, &m.FromName, &m.FromAddr, &m.ToAddrs, &m.CcAddrs, &m.Date, &m.Flags, &m.Size, &m.Snippet, &m.BodyText, &m.BodyHTML, &hasAtt, &seen, &m.CreatedAt, &m.Labels, &starred, &m.RawPath, &m.ThreadID)
	if err != nil {
		return nil, err
	}
	m.HasAttach = hasAtt == 1
	m.Seen = seen == 1
	m.Starred = starred == 1
	rows, err := s.db.Query(`SELECT id,message_id,filename,content_type,size,path,COALESCE(hash,''),COALESCE(cid,'') FROM attachments WHERE message_id=?`, id)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var a Attachment
			if err := rows.Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.Size, &a.Path, &a.Hash, &a.CID); err == nil {
				m.Attachments = append(m.Attachments, a)
			}
		}
	}
	m.Note = s.GetNote(id)
	return m, nil
}

func (s *Store) MarkSeen(id int64) error {
	_, err := s.db.Exec(`UPDATE messages SET seen=1 WHERE id=?`, id)
	return err
}

func (s *Store) GetAttachment(id int64) (*Attachment, error) {
	a := &Attachment{}
	err := s.db.QueryRow(`SELECT id,message_id,filename,content_type,size,path,COALESCE(hash,'') FROM attachments WHERE id=?`, id).
		Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.Size, &a.Path, &a.Hash)
	return a, err
}

// ---------- contacts ----------

func (s *Store) ListContacts() ([]Contact, error) {
	rows, err := s.db.Query(`SELECT id,COALESCE(account_id,0),COALESCE(name,''),COALESCE(email,''),COALESCE(phone,''),COALESCE(org,''),COALESCE(note,''),COALESCE(source,'') FROM contacts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contact
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.ID, &c.AccountID, &c.Name, &c.Email, &c.Phone, &c.Org, &c.Note, &c.Source); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CreateContact(c *Contact) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO contacts(account_id,name,email,phone,org,note,source) VALUES(?,?,?,?,?,?,?)`,
		c.AccountID, c.Name, c.Email, c.Phone, c.Org, c.Note, c.Source)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteContact(id int64) error {
	_, err := s.db.Exec(`DELETE FROM contacts WHERE id=?`, id)
	return err
}
