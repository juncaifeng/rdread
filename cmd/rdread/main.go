// Command rdread 是 Reddit 订阅与阅读工具的进程入口。
//
// 当前为脚手架：只提供 version 与 serve 两个命令，命令树将在 M1 接入 cobra。
// 设计见 docs/design.md。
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

	"github.com/juncaifeng/rdread/internal/httpapi"
	"github.com/juncaifeng/rdread/internal/version"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "rdread: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return nil
	}

	switch args[0] {
	case "version", "--version", "-v":
		fmt.Println(version.String())
		return nil
	case "serve":
		return serve(args[1:])
	case "help", "--help", "-h":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("未知命令 %q", args[0])
	}
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8787", "HTTP 监听地址")
	insecureBind := fs.Bool("insecure-bind", false, "允许绑定非回环地址（无鉴权，仅限内网）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if err := checkBind(*addr, *insecureBind); err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           httpapi.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		slog.Info("http 服务启动", "addr", *addr, "version", version.Version)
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

func usage() {
	fmt.Fprint(os.Stderr, `rdread — Reddit 订阅与阅读工具（脚手架阶段）

用法:
  rdread serve [--addr 127.0.0.1:8787] [--insecure-bind]   启动 HTTP 服务
  rdread version                                           打印版本

设计与里程碑见 docs/design.md。
`)
}
