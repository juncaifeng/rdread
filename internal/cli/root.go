// Package cli 实现命令行入口。
//
// CLI 既可以在本地模式下直接调用 core.Service，也可以通过 --backend 连接远端
// 服务端（远端模式在 M4 接入，参数位现在留好）。
package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/juncaifeng/rdread/internal/config"
	"github.com/juncaifeng/rdread/internal/core"
	"github.com/juncaifeng/rdread/internal/store"
	"github.com/juncaifeng/rdread/internal/version"
)

func versionString() string { return version.String() }

// options 是全局参数。
type options struct {
	configPath string
	dataDir    string
	backend    string
}

// Execute 运行命令树并返回进程退出码。
func Execute(args []string) int {
	root := newRoot()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "rdread: %v\n", err)
		return 1
	}
	return 0
}

func newRoot() *cobra.Command {
	o := &options{}

	root := &cobra.Command{
		Use:   "rdread",
		Short: "Reddit 订阅与阅读工具",
		Long: `rdread 把 Reddit 的订阅源增量抓取到本地 SQLite，支持离线阅读与全文检索。

常用命令:
  rdread source add r/golang     订阅一个 subreddit
  rdread sync                    立即抓取一次
  rdread ls --unread             看未读
  rdread read <id>               读帖（读完自动标已读）
  rdread serve                   起 WebUI 与常驻抓取
  rdread doctor                  体检网络、凭证、数据库`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.PersistentFlags().StringVar(&o.configPath, "config", "",
		"配置文件路径（默认依次查找 <data-dir>/config.toml、./config.toml、data/config.toml）")
	root.PersistentFlags().StringVar(&o.dataDir, "data-dir", "", "数据目录（默认取配置中的 data_dir，否则 data）")
	root.PersistentFlags().StringVar(&o.backend, "backend", "",
		"后端地址（M4 提供；留空表示本地模式，直接操作本地数据库）")

	root.AddCommand(
		newServeCmd(o),
		newSourceCmd(o),
		newSyncCmd(o),
		newListCmd(o),
		newReadCmd(o),
		newSearchCmd(o),
		newDoctorCmd(o),
		newVersionCmd(),
	)
	return root
}

// app 聚合一次命令执行所需的依赖。
type app struct {
	cfg *config.Config
	st  *store.Store
	svc *core.Service
}

func (a *app) close() {
	if a.st != nil {
		_ = a.st.Close()
	}
}

// openApp 加载配置、打开数据库并应用迁移。
func openApp(o *options) (*app, error) {
	if o.backend != "" {
		return nil, fmt.Errorf("--backend 远端模式将在 M4 提供，当前仅支持本地模式")
	}

	cfg, err := config.Load(discoverConfig(o))
	if err != nil {
		return nil, err
	}
	cfg.SetDataDir(o.dataDir)

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := st.Migrate(ctx); err != nil {
		_ = st.Close()
		return nil, err
	}

	svc, err := core.New(st, cfg)
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	return &app{cfg: cfg, st: st, svc: svc}, nil
}

// discoverConfig 按优先级定位配置文件，找不到就返回空（使用默认值与环境变量）。
func discoverConfig(o *options) string {
	if o.configPath != "" {
		return o.configPath
	}
	candidates := make([]string, 0, 3)
	if o.dataDir != "" {
		candidates = append(candidates, filepath.Join(o.dataDir, "config.toml"))
	}
	candidates = append(candidates, "config.toml", filepath.Join("data", "config.toml"))

	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "打印版本信息",
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), versionString())
			return nil
		},
	}
}
