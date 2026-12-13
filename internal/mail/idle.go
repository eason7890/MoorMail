package mail

import (
	"time"

	imapc "github.com/emersion/go-imap/client"

	"moormail/internal/store"
)

// IdleWatcherOptions 配置单个账号的 IDLE 实时监听。
type IdleWatcherOptions struct {
	SyncOpt      SyncOptions
	OnNew        func(count int)
	Logf         func(format string, args ...any)
	RefreshToken func(acc *store.Account) error // OAuth2 token 刷新回调
}

// StartIdle 为账号启动 IMAP IDLE 监听（断开指数退避重连；服务器不支持 IDLE 时由库自动回退为轮询）。
// 返回停止函数。
func StartIdle(accID int64, st *store.Store, opt IdleWatcherOptions) func() {
	stop := make(chan struct{})
	go idleLoop(accID, st, opt, stop)
	return func() {
		select {
		case <-stop:
		default:
			close(stop)
		}
	}
}

func idleSleep(stop <-chan struct{}, d time.Duration) bool {
	select {
	case <-stop:
		return false
	case <-time.After(d):
		return true
	}
}

func idleLoop(accID int64, st *store.Store, opt IdleWatcherOptions, stop <-chan struct{}) {
	backoff := 5 * time.Second
	for {
		select {
		case <-stop:
			return
		default:
		}
		run, err := idleOnce(accID, st, opt, stop)
		if err != nil && opt.Logf != nil {
			opt.Logf("idle account %d disconnected: %v", accID, err)
		}
		// 成功进入 IDLE 并稳定运行超过 30s，说明连接健康，重置退避
		if run >= 30*time.Second {
			backoff = 5 * time.Second
		}
		if !idleSleep(stop, backoff) {
			return
		}
		if backoff < 5*time.Minute {
			backoff *= 2
		}
		if backoff > 5*time.Minute {
			backoff = 5 * time.Minute
		}
	}
}

func idleOnce(accID int64, st *store.Store, opt IdleWatcherOptions, stop <-chan struct{}) (time.Duration, error) {
	acc, err := st.GetAccount(accID)
	if err != nil {
		return 0, err
	}
	if acc.AuthType == "oauth2" && opt.RefreshToken != nil {
		if err := opt.RefreshToken(acc); err != nil {
			return 0, err
		}
		if fresh, e := st.GetAccount(accID); e == nil {
			acc = fresh
		}
	}
	plainPass := ""
	if acc.AuthType != "oauth2" {
		if p, e := st.Cipher.Decrypt(acc.PasswordEnc); e == nil {
			plainPass = p
		} else {
			return 0, e
		}
	}
	c, err := dialIMAP(acc)
	if err != nil {
		return 0, err
	}
	defer c.Logout()
	if err := authIMAP(c, acc, plainPass); err != nil {
		return 0, err
	}
	sendID(c)
	if _, err := c.Select("INBOX", false); err != nil {
		return 0, err
	}
	updates := make(chan imapc.Update, 32)
	c.Updates = updates
	idleStop := make(chan struct{})
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- c.Idle(idleStop, &imapc.IdleOptions{PollInterval: 2 * time.Minute}) }()
	defer close(idleStop)

	var last uint32
	for {
		select {
		case <-stop:
			return time.Since(start), nil
		case err := <-done:
			return time.Since(start), err
		case u := <-updates:
			switch ev := u.(type) {
			case *imapc.MailboxUpdate:
				var n uint32
				if ev.Mailbox != nil {
					n = ev.Mailbox.Messages
				}
				if n > last {
					if res, e := SyncAccount(acc, plainPass, st, opt.SyncOpt); e == nil && res.Messages > 0 && opt.OnNew != nil {
						opt.OnNew(res.Messages)
					}
					last = n
				}
			}
		}
	}
}
