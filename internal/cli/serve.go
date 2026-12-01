package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/juncaifeng/rdread/internal/httpapi"
	"github.com/juncaifeng/rdread/internal/ingest"
)

func newServeCmd(o *options) *cobra.Command {
	var (
		addr       string
		insecure   bool
		noSchedule bool
	)

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "启动 HTTP 服务（WebUI + REST）与常驻抓取调度",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			cfg := a.cfg
			if cmd.Flags().Changed("addr") {
				cfg.Server.Addr = addr
			}
			if insecure {
				cfg.Server.InsecureBind = true
			}
			if err := checkBind(cfg.Server.Addr, cfg.Server.InsecureBind); err != nil {
				return err
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			if !noSchedule {
				switch {
				case credentialsAvailable(ctx, a):
					sched := ingest.NewScheduler(
						a.st, a.svc.Ingester(),
						time.Duration(cfg.Ingest.SchedulerTickS)*time.Second,
						slog.Default(),
					)
					go sched.Run(ctx)
					slog.Info("抓取调度已启动", "tick", fmt.Sprintf("%ds", cfg.Ingest.SchedulerTickS))
				default:
					slog.Warn("未配置 Reddit 凭证，抓取调度未启动；配置后重启即可，详情见 rdread doctor")
				}
			}

			srv := &http.Server{
				Addr:              cfg.Server.Addr,
				Handler:           httpapi.New(a.svc),
				ReadHeaderTimeout: 10 * time.Second,
			}

			errCh := make(chan error, 1)
			go func() {
				slog.Info("http 服务启动", "addr", cfg.Server.Addr, "version", versionString())
				if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					errCh <- err
				}
			}()

			select {
			case err := <-errCh:
				return err
			case <-ctx.Done():
				slog.Info("收到退出信号，正在关闭")
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				return srv.Shutdown(shutdownCtx)
			}
		},
	}

	cmd.Flags().StringVar(&addr, "addr", "", "监听地址（默认取配置，通常 127.0.0.1:8787）")
	cmd.Flags().BoolVar(&insecure, "insecure-bind", false, "允许绑定非回环地址（服务无鉴权，仅限可信内网）")
	cmd.Flags().BoolVar(&noSchedule, "no-schedule", false, "只起 HTTP 服务，不启动抓取调度")
	return cmd
}

// credentialsAvailable 判断是否有可用的凭证来源，避免调度器空转刷错误日志。
func credentialsAvailable(ctx context.Context, a *app) bool {
	if a.cfg.Reddit.Configured() {
		return true
	}
	if _, err := a.st.LoadToken(ctx); err == nil {
		return true
	}
	return false
}

// checkBind 拦住"无鉴权却监听公网"这种最常见的误配置。
func checkBind(addr string, insecureBind bool) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("地址格式错误 %q: %w", addr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		if !insecureBind {
			return fmt.Errorf("拒绝监听 %q：服务无鉴权，如需内网访问请显式加 --insecure-bind", addr)
		}
		slog.Warn("正在监听非回环地址且无鉴权，请确认所在网络可信", "addr", addr)
	}
	return nil
}
