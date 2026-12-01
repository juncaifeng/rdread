package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

const (
	statusOK   = "ok"
	statusWarn = "warn"
	statusFail = "fail"
	statusSkip = "skip"
)

type checkResult struct {
	Name   string
	Status string
	Detail string
	Hint   string
}

// newDoctorCmd 一次性把"到底是网络、凭证、数据库还是代理的问题"问清楚。
// 设计文档把它列在 M1，因为这几项定不下来后续全是返工。
func newDoctorCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "体检配置、数据库、代理连通性与 Reddit 授权",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			a, err := openApp(o)
			if err != nil {
				fmt.Fprintf(out, "[fail] 启动失败: %v\n", err)
				return err
			}
			defer a.close()

			checks := runChecks(ctx, a)

			w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "检查项\t结果\t详情")
			for _, c := range checks {
				fmt.Fprintf(w, "%s\t%s\t%s\n", c.Name, marker(c.Status), c.Detail)
			}
			w.Flush()

			var hints []checkResult
			for _, c := range checks {
				if c.Hint != "" && c.Status != statusOK {
					hints = append(hints, c)
				}
			}
			if len(hints) > 0 {
				fmt.Fprintln(out, "\n需要处理：")
				for _, c := range hints {
					fmt.Fprintf(out, "  • %s：%s\n", c.Name, c.Hint)
				}
			}

			for _, c := range checks {
				if c.Status == statusFail {
					return errors.New("体检未通过，见上方结果")
				}
			}
			fmt.Fprintln(out, "\n全部关键项通过。")
			return nil
		},
	}
}

func marker(status string) string {
	switch status {
	case statusOK:
		return "[ok]"
	case statusWarn:
		return "[warn]"
	case statusFail:
		return "[fail]"
	default:
		return "[skip]"
	}
}

func runChecks(ctx context.Context, a *app) []checkResult {
	var checks []checkResult
	add := func(c checkResult) { checks = append(checks, c) }

	cfg := a.cfg

	// 1. 配置
	uaBad := strings.Contains(cfg.Reddit.UserAgent, "CHANGEME")
	cfgDetail := fmt.Sprintf("数据目录 %s", cfg.DataDir)
	if uaBad {
		add(checkResult{"配置", statusWarn, cfgDetail + "，User-Agent 仍为默认值",
			"User-Agent 请填成 platform:appid:version (by /u/你的账号)，否则 Reddit 可能直接拒绝"})
	} else {
		add(checkResult{"配置", statusOK, cfgDetail, ""})
	}

	// 2. 数据目录可写
	probe := filepath.Join(cfg.DataDir, ".doctor-probe")
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		add(checkResult{"数据目录", statusFail, err.Error(), "检查目录权限，或用 --data-dir 指定可写位置"})
	} else if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		add(checkResult{"数据目录", statusFail, err.Error(), "目录不可写，检查权限"})
	} else {
		_ = os.Remove(probe)
		add(checkResult{"数据目录", statusOK, "可读写", ""})
	}

	// 3. 数据库与检索能力
	caps, err := a.st.Inspect(ctx)
	switch {
	case err != nil:
		add(checkResult{"数据库", statusFail, err.Error(), "删除 data/rdread.db 重新初始化，或检查磁盘"})
	case !caps.FTS5:
		add(checkResult{"数据库", statusFail, fmt.Sprintf("schema v%d，未启用 FTS5", caps.Version),
			"当前 SQLite 驱动缺少 FTS5，需升级 modernc.org/sqlite"})
	case !caps.TrigramFTS:
		add(checkResult{"数据库", statusWarn, fmt.Sprintf("schema v%d，%s，无 trigram 分词器", caps.Version, caps.JournalMode),
			"中文检索会退化为 LIKE 子串匹配"})
	default:
		add(checkResult{"数据库", statusOK,
			fmt.Sprintf("schema v%d，%s，FTS5 + trigram 可用", caps.Version, caps.JournalMode), ""})
	}

	// 4. 凭证
	_, tokenErr := a.st.LoadToken(ctx)
	hasStored := tokenErr == nil
	switch {
	case cfg.Reddit.Configured():
		add(checkResult{"凭证", statusOK, "已配置账号 " + cfg.Reddit.Username, ""})
	case hasStored:
		add(checkResult{"凭证", statusOK, "已保存 refresh token，无需密码", ""})
	default:
		add(checkResult{"凭证", statusWarn, "未配置，抓取不可用",
			"设置 RDRREAD_REDDIT_CLIENT_ID / _CLIENT_SECRET / _USERNAME / _PASSWORD（reddit.com/prefs/apps 建 script 应用），或写进 config.toml"})
	}

	// 5. 网络可达性
	status, err := probeReddit(ctx, cfg.Reddit.Proxy, cfg.Reddit.UserAgent)
	switch {
	case err != nil:
		add(checkResult{"网络", statusFail, err.Error(),
			"Reddit 需要代理：设置 [reddit] proxy 或环境变量 HTTPS_PROXY"})
	case status >= 500:
		add(checkResult{"网络", statusWarn, fmt.Sprintf("reddit.com 返回 %d", status), "Reddit 侧异常，稍后重试"})
	default:
		add(checkResult{"网络", statusOK, fmt.Sprintf("reddit.com 可达（HTTP %d）", status), ""})
	}

	// 6. 授权
	switch {
	case !cfg.Reddit.Configured() && !hasStored:
		add(checkResult{"授权", statusSkip, "无凭证，跳过", ""})
	default:
		me, err := a.svc.Client().Me(ctx)
		if err != nil {
			add(checkResult{"授权", statusFail, err.Error(),
				"检查 client_id/secret、账号密码、两步验证；代理不通也会报这里"})
		} else {
			add(checkResult{"授权", statusOK,
				fmt.Sprintf("u/%s（link %d / comment %d）", me.Name, me.LinkKarma, me.CommentKarma), ""})
		}
	}

	// 7. 额度
	remaining, reset := a.svc.Client().LimiterState()
	if remaining < 0 {
		add(checkResult{"额度", statusSkip, "尚未发起请求，暂无快照", ""})
	} else {
		detail := fmt.Sprintf("剩余 %d", remaining)
		if !reset.IsZero() {
			detail += "，重置于 " + reset.Format("15:04:05")
		}
		add(checkResult{"额度", statusOK, detail, ""})
	}

	// 8. ffmpeg（M3 才用，但提前暴露缺失）
	ff := cfg.Media.FFmpeg
	if ff == "" {
		ff = "ffmpeg"
	}
	if path, err := exec.LookPath(ff); err == nil {
		add(checkResult{"ffmpeg", statusOK, path, ""})
	} else {
		add(checkResult{"ffmpeg", statusWarn, "未找到",
			"只影响 M3 的 v.redd.it 视频合流；缺失时视频会降级为原站链接"})
	}

	return checks
}

// probeReddit 用一次普通页面请求判断网络与代理是否通。
// 只要拿到 HTTP 响应就说明链路可达，状态码交给调用方判断。
func probeReddit(ctx context.Context, proxy, userAgent string) (int, error) {
	proxyFn := http.ProxyFromEnvironment
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil {
			return 0, fmt.Errorf("代理地址非法 %q: %w", proxy, err)
		}
		proxyFn = http.ProxyURL(u)
	}

	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:               proxyFn,
			DialContext:         (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
			TLSHandshakeTimeout: 8 * time.Second,
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.reddit.com/", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	// 读掉少量内容以便连接能复用/正常关闭。
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<12))
	return resp.StatusCode, nil
}
