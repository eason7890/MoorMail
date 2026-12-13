package mail

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/emersion/go-imap"
	imapc "github.com/emersion/go-imap/client"

	"moormail/internal/store"
)

// newAppendLiteral 返回一个可被 io 正常读到 EOF 的 imap.Literal。
// 必须用 *bytes.Reader（带 Len 与正确的读取游标），不能用手写的值接收者切片包装，
// 否则 Read 永远不会推进游标导致 c.Append 死循环。
func newAppendLiteral(raw []byte) imap.Literal { return bytes.NewReader(raw) }

func uidSeq(uid uint32) *imap.SeqSet {
	s := new(imap.SeqSet)
	s.AddNum(uid)
	return s
}

// executeIMAPOp 在一条已登录的 IMAP 连接上执行单个回写操作。
func executeIMAPOp(c *imapc.Client, op store.IMAPOp) error {
	switch op.Op {
	case "seen", "unseen", "star", "unstar":
		if _, err := c.Select(op.FolderPath, false); err != nil {
			return fmt.Errorf("选择文件夹失败: %w", err)
		}
		var flagsOp imap.FlagsOp = imap.AddFlags
		var flag string
		switch op.Op {
		case "seen":
			flag = imap.SeenFlag
		case "unseen":
			flagsOp, flag = imap.RemoveFlags, imap.SeenFlag
		case "star":
			flag = imap.FlaggedFlag
		case "unstar":
			flagsOp, flag = imap.RemoveFlags, imap.FlaggedFlag
		}
		item := imap.FormatFlagsOp(flagsOp, true)
		return c.UidStore(uidSeq(op.UID), item, []interface{}{flag}, nil)
	case "move":
		if _, err := c.Select(op.FolderPath, false); err != nil {
			return fmt.Errorf("选择源文件夹失败: %w", err)
		}
		seq := uidSeq(op.UID)
		if err := c.UidMove(seq, op.Arg); err == nil {
			return nil
		}
		// MOVE 扩展失败/不可用：降级为 COPY + STORE \Deleted + EXPUNGE。
		if err := c.UidCopy(seq, op.Arg); err != nil {
			return fmt.Errorf("MOVE 降级 COPY 失败: %w", err)
		}
		item := imap.FormatFlagsOp(imap.AddFlags, true)
		if err := c.UidStore(seq, item, []interface{}{imap.DeletedFlag}, nil); err != nil {
			return fmt.Errorf("MOVE 降级 STORE \\Deleted 失败: %w", err)
		}
		return c.Expunge(nil)
	case "delete":
		if _, err := c.Select(op.FolderPath, false); err != nil {
			return fmt.Errorf("选择文件夹失败: %w", err)
		}
		item := imap.FormatFlagsOp(imap.AddFlags, true)
		if err := c.UidStore(uidSeq(op.UID), item, []interface{}{imap.DeletedFlag}, nil); err != nil {
			return err
		}
		return c.Expunge(nil)
	case "append_sent":
		raw, err := os.ReadFile(op.RawPath)
		if err != nil {
			return fmt.Errorf("读取待归档原文失败: %w", err)
		}
		dest := op.Arg
		if dest == "" {
			dest = "Sent"
		}
		if err := c.Append(dest, []string{imap.SeenFlag}, time.Now(), newAppendLiteral(raw)); err != nil {
			return err
		}
		// APPEND 成功后清理临时 .eml，避免队列文件长期堆积。
		_ = os.Remove(op.RawPath)
		return nil
	default:
		return fmt.Errorf("未知 IMAP 操作: %s", op.Op)
	}
}

// ProcessIMAPQueue 拉取某账号到期的回写队列项并逐条重放（断网/超时的事务留待下次）。
func ProcessIMAPQueue(acc *store.Account, plainPass string, st *store.Store, logf func(string, ...any)) {
	ops, err := st.DueIMAPOps(acc.ID, time.Now().Unix(), 200)
	if err != nil || len(ops) == 0 {
		return
	}
	c, err := dialIMAP(acc)
	if err != nil {
		if logf != nil {
			logf("imap queue: 连接失败（保留队列稍后重试）: %v", err)
		}
		return
	}
	defer c.Logout()
	if err := authIMAP(c, acc, plainPass); err != nil {
		if logf != nil {
			logf("imap queue: 登录失败（保留队列稍后重试）: %v", err)
		}
		return
	}
	for _, op := range ops {
		if err := executeIMAPOp(c, op); err != nil {
			if logf != nil {
				logf("imap queue: 操作 %s(uid=%d) 失败: %v", op.Op, op.UID, err)
			}
			_ = st.MarkIMAPOpFailed(op.ID, op.Attempts, err.Error())
			continue
		}
		_ = st.MarkIMAPOpDone(op.ID)
	}
}

// RunIMAPOp 立即尝试执行单个回写操作；失败则返回错误供调用方入队重试。
func RunIMAPOp(acc *store.Account, plainPass string, op store.IMAPOp) error {
	c, err := dialIMAP(acc)
	if err != nil {
		return err
	}
	defer c.Logout()
	if err := authIMAP(c, acc, plainPass); err != nil {
		return err
	}
	return executeIMAPOp(c, op)
}
