package api

import (
	"context"
	"net/http"
	"time"

	"moormail/internal/notify"
	"moormail/internal/store"
)

func (s *Server) handleGetNotify(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.st.GetNotifyConfigMasked()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, cfg)
}

func (s *Server) handleSaveNotify(w http.ResponseWriter, r *http.Request) {
	var in store.NotifyConfig
	if err := readJSON(w, r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	// 生效账号必须属于当前用户
	sess := userFrom(r)
	var ids []int64
	for _, id := range in.AccountIDs {
		if id <= 0 {
			continue
		}
		if !s.accountOwned(sess.UserID, id) {
			writeErr(w, 400, "包含非本人的账号")
			return
		}
		ids = append(ids, id)
	}
	in.AccountIDs = ids
	if err := s.st.SaveNotifyConfig(in); err != nil {
		writeInternalErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleTestAI(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.st.GetNotifyConfig()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	sample := notify.MailInput{
		AccountEmail: "test@example.com",
		From:         "Example 服务 <no-reply@example.com>",
		Subject:      "您的登录验证码",
		BodyText:     "您好，您的登录验证码是 123456，5 分钟内有效。如非本人操作请忽略。",
	}
	start := time.Now()
	var res *notify.AnalysisResult
	usedFallback := false
	var aiErr string
	if cfg.AIEnabled {
		to := time.Duration(cfg.AITimeoutSec) * time.Second
		if to <= 0 {
			to = 20 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), to)
		rr, e := notify.Analyze(ctx, cfg, sample)
		cancel()
		if e == nil && rr != nil {
			res = rr
		} else {
			usedFallback = true
			if e != nil {
				aiErr = e.Error()
			}
		}
	} else {
		usedFallback = true
	}
	if res == nil {
		res = notify.FallbackAnalyze(sample)
	}
	writeJSON(w, 200, map[string]any{
		"ok":           true,
		"result":       res,
		"usedFallback": usedFallback,
		"aiError":      aiErr,
		"elapsedMs":    time.Since(start).Milliseconds(),
	})
}

func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel string `json:"channel"`
	}
	if err := readJSON(w, r, &req); err != nil || req.Channel == "" {
		writeErr(w, 400, "参数错误")
		return
	}
	cfg, err := s.st.GetNotifyConfig()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if e := notify.SendTest(ctx, cfg, req.Channel); e != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": e.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleAIAnalyze(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 400, "无效ID")
		return
	}
	m, owned := s.msgOwned(userFrom(r).UserID, id)
	if !owned || m == nil {
		denyOwnership(w)
		return
	}
	acc, err := s.st.GetAccount(m.AccountID)
	if err != nil {
		writeErr(w, 404, "账号不存在")
		return
	}
	cfg, err := s.st.GetNotifyConfig()
	if err != nil {
		writeInternalErr(w, err)
		return
	}
	in := notify.InputFromMessage(acc, m)
	start := time.Now()
	var res *notify.AnalysisResult
	usedFallback := false
	var aiErr string
	if cfg.AIEnabled {
		to := time.Duration(cfg.AITimeoutSec) * time.Second
		if to <= 0 {
			to = 20 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), to)
		rr, e := notify.Analyze(ctx, cfg, in)
		cancel()
		if e == nil && rr != nil {
			res = rr
		} else {
			usedFallback = true
			if e != nil {
				aiErr = e.Error()
			}
		}
	} else {
		usedFallback = true
	}
	if res == nil {
		res = notify.FallbackAnalyze(in)
	}
	writeJSON(w, 200, map[string]any{
		"ok":           true,
		"result":       res,
		"usedFallback": usedFallback,
		"aiError":      aiErr,
		"elapsedMs":    time.Since(start).Milliseconds(),
	})
}
