// 帮开门服务端入口：装配 config/store/auth/hub/httpapi/webui，提供 REST、WebSocket、
// 头像静态目录与内嵌 H5，并在收到 SIGINT/SIGTERM 时优雅退出。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"bangkaimeng/server/internal/auth"
	"bangkaimeng/server/internal/config"
	"bangkaimeng/server/internal/httpapi"
	"bangkaimeng/server/internal/hub"
	"bangkaimeng/server/internal/store"
	"bangkaimeng/server/internal/webui"
)

func main() {
	configPath := flag.String("config", config.DefaultPath, "config.yaml 配置文件路径")
	flag.Parse()
	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	// 相对头像路径由本服务提供静态文件：提前确保目录存在，方便运维直接往里面放头像。
	// 注意错误信息不输出头像目录物理路径。
	if cfg.AvatarBaseIsLocal() {
		if err := os.MkdirAll(cfg.AvatarDir, 0o755); err != nil {
			return errors.New("创建头像目录失败，请检查 avatar.dir 配置与权限")
		}
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("初始化数据库失败: %w", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			slog.Warn("关闭数据库失败", "err", err)
		}
	}()

	authMgr, err := auth.New(cfg.SharedPassword, cfg.SessionTTL)
	if err != nil {
		return fmt.Errorf("初始化鉴权失败: %w", err)
	}
	doorHub, err := hub.New(st, authMgr, hub.Options{
		RequestTTL:    cfg.RequestTTL,
		AvatarBaseURL: cfg.AvatarBaseURL,
		AvatarExt:     cfg.AvatarExt,
	})
	if err != nil {
		return fmt.Errorf("初始化实时服务失败: %w", err)
	}
	api, err := httpapi.New(httpapi.Deps{
		Config: cfg,
		Auth:   authMgr,
		Hub:    doorHub,
		Web:    webui.Dist(),
	})
	if err != nil {
		return fmt.Errorf("初始化 HTTP 服务失败: %w", err)
	}

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// 不设置 WriteTimeout：WebSocket 是长连接，由连接自身的 15 秒心跳/45 秒读超时管理。
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("监听地址 %s 失败: %w", cfg.Addr, err)
	}

	hubCtx, cancelHub := context.WithCancel(context.Background())
	hubDone := make(chan struct{})
	go func() {
		doorHub.Run(hubCtx)
		close(hubDone)
	}()

	serveErrCh := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrCh <- err
			return
		}
		serveErrCh <- nil
	}()

	slog.Info("帮开门服务已启动",
		"addr", ln.Addr().String(),
		"avatar_base_url", cfg.AvatarBaseURL,
		"request_ttl", cfg.RequestTTL.String(),
		"session_ttl", cfg.SessionTTL.String(),
	)

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	var serveErr error
	select {
	case <-signalCtx.Done():
		slog.Info("收到退出信号，开始优雅关闭")
	case err := <-serveErrCh:
		if err != nil {
			serveErr = fmt.Errorf("HTTP 服务异常退出: %w", err)
		}
	}

	cancelHub()
	doorHub.CloseAll(websocket.StatusGoingAway, "服务维护中")

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	shutdownErr := httpServer.Shutdown(shutdownCtx)
	cancelShutdown()
	if shutdownErr != nil {
		slog.Warn("HTTP 优雅关闭超时，强制关闭", "err", shutdownErr)
		_ = httpServer.Close()
	}

	select {
	case <-hubDone:
	case <-time.After(2 * time.Second):
		slog.Warn("后台任务未在预期时间内退出")
	}

	if serveErr != nil {
		return serveErr
	}
	slog.Info("帮开门服务已退出")
	return nil
}
