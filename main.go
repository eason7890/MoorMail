package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"moormail/internal/api"
	"moormail/internal/config"
	"moormail/internal/mail"
	"moormail/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		addr := os.Getenv("MOORMAIL_ADDR")
		if addr == "" {
			addr = ":8080"
		}
		host := addr
		if strings.HasPrefix(host, ":") {
			host = "127.0.0.1" + host
		}
		base := strings.TrimSpace(os.Getenv("BASE_PATH"))
		if base != "" {
			if !strings.HasPrefix(base, "/") {
				base = "/" + base
			}
			base = strings.TrimRight(base, "/")
		}
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get("http://" + host + base + "/healthz")
		if err != nil || resp.StatusCode != 200 {
			os.Exit(1)
		}
		resp.Body.Close()
		os.Exit(0)
	}

	cfg := config.Load()
	if cfg.GOGC > 0 {
		debug.SetGCPercent(cfg.GOGC)
	}
	if cfg.MemLimitMB > 0 {
		debug.SetMemoryLimit(int64(cfg.MemLimitMB) << 20)
	}

	st, err := store.Open(cfg.DataDir+"/moormail.db", cfg.Secret)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	// 管理员密码重置：moormail -reset-admin（密码取自 ADMIN_PASSWORD 环境变量）
	if len(os.Args) > 1 && os.Args[1] == "-reset-admin" {
		hash, herr := bcrypt.GenerateFromPassword([]byte(cfg.AdminPassword), bcrypt.DefaultCost)
		if herr != nil {
			log.Fatal(herr)
		}
		if err := st.ResetAdmin(cfg.AdminUser, string(hash)); err != nil {
			log.Fatalf("重置管理员失败: %v", err)
		}
		log.Printf("已重置管理员 %s 的密码（取自 ADMIN_PASSWORD），并清除其两步验证。", cfg.AdminUser)
		return
	}

	createdAdmin := false
	if n, cerr := st.CountUsers(); cerr != nil {
		log.Fatalf("检查用户失败: %v", cerr)
	} else if n == 0 {
		hash, herr := bcrypt.GenerateFromPassword([]byte(cfg.AdminPassword), bcrypt.DefaultCost)
		if herr != nil {
			log.Fatal(herr)
		}
		if err := st.EnsureAdmin(cfg.AdminUser, string(hash)); err != nil {
			log.Fatalf("初始化管理员失败: %v", err)
		}
		createdAdmin = true
	}

	mail.SetDefaultProxy(cfg.Proxy)

	srv := api.New(cfg, st)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartBackgroundSync(ctx)
	srv.StartIdleWatchers(ctx)
	srv.StartDraftScheduler(ctx)
	srv.StartBackupScheduler(ctx)
	srv.StartNotifier(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	log.Printf("========================================")
	log.Printf(" MoorMail 已启动")
	log.Printf(" 访问地址: http://%s", cfg.Addr)
	log.Printf(" 数据目录: %s", cfg.DataDir)
	if createdAdmin {
		log.Printf(" 已初始化管理员账号: %s（密码取自 ADMIN_PASSWORD，登录后请尽快修改）", cfg.AdminUser)
	} else {
		log.Printf(" 管理员账号: %s", cfg.AdminUser)
	}
	log.Printf(" Outlook OAuth2: %s", oauthState(cfg.MSClientID))
	log.Printf("========================================")

	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务异常: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Printf("收到退出信号，开始优雅关闭…")
	sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer scancel()
	srv.BeginShutdown()
	_ = httpSrv.Shutdown(sctx)
	cancel()
	srv.WaitBackground(10 * time.Second)
	_ = st.Close()
	log.Printf("已安全退出")
}

func oauthState(clientID string) string {
	if clientID == "" {
		return "未配置 MS_CLIENT_ID（Outlook 只能用基础认证，微软已停用，建议配置）"
	}
	return "已配置"
}
