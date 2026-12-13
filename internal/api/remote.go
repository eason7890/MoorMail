package api

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"moormail/internal/mail"
	"moormail/internal/store"
)

// enqueueRemote 为一条消息生成远端 IMAP 回写任务；本地导入/移动产生的
// 高位本地 UID（>=1e9）或缺少账号时直接跳过。入队后异步尝试即时执行，
// 失败则由后台同步周期按退避重放。
func (s *Server) enqueueRemote(msgID int64, op, arg string) {
	m, err := s.st.GetMessage(msgID)
	if err != nil || m.UID == 0 || m.UID >= 1000000000 {
		return
	}
	fp, err := s.st.FolderPathByID(m.FolderID)
	if err != nil || fp == "" {
		return
	}
	e := store.IMAPOp{AccountID: m.AccountID, Op: op, FolderPath: fp, UID: m.UID, Arg: arg}
	if err := s.st.EnqueueIMAPOp(e); err != nil {
		return
	}
	s.goBackground(func() { s.flushIMAPQueue(m.AccountID) })
}

// enqueueRemoteBefore 在本地状态变更前，用给定的远端位置生成回写任务
// （用于删除/移动这类本地 folder/UID 会立刻变化的场景）。
func (s *Server) enqueueRemoteBefore(accountID int64, folderPath string, uid uint32, op, arg string) {
	if uid == 0 || uid >= 1000000000 || folderPath == "" {
		return
	}
	if err := s.st.EnqueueIMAPOp(store.IMAPOp{AccountID: accountID, Op: op, FolderPath: folderPath, UID: uid, Arg: arg}); err != nil {
		return
	}
	s.goBackground(func() { s.flushIMAPQueue(accountID) })
}

// flushIMAPQueue 立即尝试重放某账号的远端回写队列。
func (s *Server) flushIMAPQueue(accID int64) {
	acc, err := s.st.GetAccount(accID)
	if err != nil {
		return
	}
	pass := ""
	if acc.AuthType != "oauth2" {
		p, e := s.st.Cipher.Decrypt(acc.PasswordEnc)
		if e != nil {
			return
		}
		pass = p
	} else if err := s.ensureFreshToken(acc); err != nil {
		return
	}
	mail.ProcessIMAPQueue(acc, pass, s.st, func(f string, a ...any) { log.Printf(f, a...) })
}

// archiveSent 发信成功后把原文 APPEND 到远端 \Sent 文件夹（断网则入队重试）。
func (s *Server) archiveSent(acc *store.Account, msg mail.OutgoingMessage) {
	sentPath := s.st.SentFolderPath(acc.ID)
	if sentPath == "" {
		return
	}
	// 大附件邮件跳过内存内组装原文，避免与 90MB 红线冲突（远端仍可由邮箱客户端自行归档）。
	var total int64
	for _, a := range msg.Attachments {
		if fi, err := os.Stat(a.Path); err == nil {
			total += fi.Size()
		}
	}
	if total > 20<<20 {
		return
	}
	raw, err := mail.BuildRawMessage(acc, msg)
	if err != nil || len(raw) == 0 {
		return
	}
	dir := filepath.Join(s.cfg.DataDir, "eml", "sent", fmt.Sprintf("%d", acc.ID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	full := filepath.Join(dir, fmt.Sprintf("%d.eml", time.Now().UnixNano()))
	if err := os.WriteFile(full, raw, 0o644); err != nil {
		return
	}
	if err := s.st.EnqueueIMAPOp(store.IMAPOp{AccountID: acc.ID, Op: "append_sent", Arg: sentPath, RawPath: full}); err != nil {
		return
	}
	accID := acc.ID
	s.goBackground(func() { s.flushIMAPQueue(accID) })
}

// goBackground 统一纳管后台 goroutine，供优雅退出等待。
func (s *Server) goBackground(fn func()) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() { _ = recover() }()
		fn()
	}()
}
