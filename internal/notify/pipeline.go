package notify

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"moormail/internal/store"
)

type notifyJob struct {
	acc    *store.Account
	folder *store.Folder
	msg    *store.Message
}

// Dispatcher 是有界队列 + 多 worker 的异步通知流水线。
type Dispatcher struct {
	st   *store.Store
	q    chan notifyJob
	logf func(string, ...any)
}

// NewDispatcher 创建流水线（队列容量 200）。
func NewDispatcher(st *store.Store) *Dispatcher {
	return &Dispatcher{st: st, q: make(chan notifyJob, 200), logf: func(f string, a ...any) { log.Printf(f, a...) }}
}

// Enqueue 非阻塞投递；队列满则丢弃并记录（避免拖慢同步）。
func (d *Dispatcher) Enqueue(acc *store.Account, folder *store.Folder, msg *store.Message) {
	if d == nil || msg == nil {
		return
	}
	select {
	case d.q <- notifyJob{acc: acc, folder: folder, msg: msg}:
	default:
		d.logf("notify: 队列已满，丢弃消息 %d", msg.ID)
	}
}

// Start 启动 2 个 worker，挂载到外部 WaitGroup 以支持优雅退出。
func (d *Dispatcher) Start(wg *sync.WaitGroup, ctx context.Context) {
	if d == nil {
		return
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case j, ok := <-d.q:
					if !ok {
						return
					}
					d.process(ctx, j)
				}
			}
		}()
	}
}

func (d *Dispatcher) process(ctx context.Context, j notifyJob) {
	cfg, err := d.st.GetNotifyConfig()
	if err != nil || !cfg.NotifyEnabled {
		return
	}
	if j.folder == nil {
		return
	}
	sp := strings.ToLower(j.folder.Special)
	p := strings.ToLower(j.folder.Path)
	if !(sp == "inbox" || p == "inbox" || strings.HasSuffix(p, "/inbox")) {
		return // 仅收件箱
	}
	if len(cfg.AccountIDs) > 0 {
		found := false
		for _, id := range cfg.AccountIDs {
			if id == j.acc.ID {
				found = true
				break
			}
		}
		if !found {
			return
		}
	}
	if j.msg.Date > 0 && time.Since(time.Unix(j.msg.Date, 0)) > 30*time.Minute {
		return // 防轰炸：仅 30 分钟内新邮件
	}

	in := InputFromMessage(j.acc, j.msg)
	var res *AnalysisResult
	if cfg.AIEnabled {
		to := time.Duration(cfg.AITimeoutSec) * time.Second
		if to <= 0 {
			to = 20 * time.Second
		}
		actx, cancel := context.WithTimeout(ctx, to)
		r, e := Analyze(actx, cfg, in)
		cancel()
		if e == nil && r != nil {
			res = r
		} else if e != nil {
			d.logf("notify: AI 分析失败，降级本地分析: %v", e)
		}
	}
	if res == nil {
		res = FallbackAnalyze(in)
	}

	if cfg.QuietEnabled && InQuiet(time.Now(), cfg.QuietStart, cfg.QuietEnd) {
		if !(res.Category == "otp" && cfg.OTPBypassQuiet) {
			return
		}
	}

	wecom, tg, skip := RenderNotification(cfg, res, j.acc, j.msg)
	if skip {
		return
	}
	if !cfg.WeComEnabled && !cfg.TGEnabled {
		return
	}
	// 原子标记，防并发重复推送
	ok, err := d.st.MarkMessageNotified(j.msg.ID)
	if err != nil || !ok {
		return
	}
	if cfg.WeComEnabled {
		if e := SendWeCom(ctx, cfg, wecom); e != nil {
			d.logf("notify: 企微推送失败 msg=%d: %v", j.msg.ID, e)
		}
	}
	if cfg.TGEnabled {
		if e := SendTelegram(ctx, cfg, tg); e != nil {
			d.logf("notify: Telegram 推送失败 msg=%d: %v", j.msg.ID, e)
		}
	}
}

// InQuiet 判断 now 是否落在免打扰时段（支持跨午夜，如 23:00-07:00）。
func InQuiet(now time.Time, start, end string) bool {
	sh, sm, ok1 := parseHM(start)
	eh, em, ok2 := parseHM(end)
	if !ok1 || !ok2 {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	s := sh*60 + sm
	e := eh*60 + em
	if s == e {
		return false
	}
	if s < e {
		return cur >= s && cur < e
	}
	return cur >= s || cur < e // 跨午夜
}

func parseHM(s string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}
