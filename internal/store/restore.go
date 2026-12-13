package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func pendingRestorePath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), ".restore-pending.db")
}

// applyPendingRestore 在 Open 前应用上传的待恢复数据库：先备份当前库，再原子替换。
func applyPendingRestore(dbPath string) {
	p := pendingRestorePath(dbPath)
	if _, err := os.Stat(p); err != nil {
		return
	}
	bak := dbPath + ".pre-restore-" + time.Now().Format("20060102150405")
	for _, ext := range []string{"", "-wal", "-shm"} {
		if _, e := os.Stat(dbPath + ext); e == nil {
			_ = os.Rename(dbPath+ext, bak+ext)
		}
	}
	if err := os.Rename(p, dbPath); err != nil {
		// 回滚
		for _, ext := range []string{"", "-wal", "-shm"} {
			if _, e := os.Stat(bak + ext); e == nil {
				_ = os.Rename(bak+ext, dbPath+ext)
			}
		}
		return
	}
	_ = os.Chmod(dbPath, 0o600)
}

// ValidateBackupFile 校验上传文件是否为有效的 MoorMail SQLite 备份。
func ValidateBackupFile(path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return fmt.Errorf("无法打开备份文件")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var ic string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
		return fmt.Errorf("备份文件损坏或不是有效 SQLite 数据库")
	}
	for _, t := range []string{"users", "accounts", "messages", "folders"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, t).Scan(&n); err != nil || n == 0 {
			return fmt.Errorf("不是有效的 MoorMail 备份（缺少表 %s）", t)
		}
	}
	return nil
}
