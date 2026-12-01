package cli

import (
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"
)

func newSourceCmd(o *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "source",
		Short: "管理订阅源",
	}

	cmd.AddCommand(
		newSourceAddCmd(o),
		newSourceListCmd(o),
		newSourceRemoveCmd(o),
		newSourceToggleCmd(o, true),
		newSourceToggleCmd(o, false),
	)
	return cmd
}

func newSourceAddCmd(o *options) *cobra.Command {
	var (
		interval int
		priority int
		disabled bool
	)

	cmd := &cobra.Command{
		Use:   "add <r/name>",
		Short: "新增订阅源（M1 支持 subreddit，含 a+b 组合路径）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			src, err := a.svc.AddSource(cmd.Context(), args[0])
			if err != nil {
				return err
			}

			changed := false
			if cmd.Flags().Changed("interval") && interval > 0 {
				src.PollIntervalS = interval
				changed = true
			}
			if cmd.Flags().Changed("priority") {
				src.Priority = priority
				changed = true
			}
			if disabled {
				src.Enabled = false
				changed = true
			}
			if changed {
				if err := a.svc.UpdateSourceParams(cmd.Context(), src); err != nil {
					return err
				}
			}

			fmt.Fprintf(cmd.OutOrStdout(), "已订阅 %s（id=%d，每 %ds 抓取一次）\n",
				src.Name, src.ID, src.PollIntervalS)
			return nil
		},
	}

	cmd.Flags().IntVar(&interval, "interval", 0, "抓取间隔（秒），默认取配置")
	cmd.Flags().IntVar(&priority, "priority", 100, "优先级，数字越小越优先")
	cmd.Flags().BoolVar(&disabled, "disabled", false, "创建后暂不启用")
	return cmd
}

func newSourceListCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "列出订阅源及其健康状态",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			sources, err := a.svc.ListSources(cmd.Context())
			if err != nil {
				return err
			}
			if len(sources) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "还没有订阅源，执行 rdread source add r/golang")
				return nil
			}

			tbl := newTable("ID", "名称", "状态", "间隔", "最近成功", "失败", "下次抓取")
			now := time.Now().Unix()
			for _, src := range sources {
				state := "启用"
				if !src.Enabled {
					state = "停用"
				}
				lastOK := "-"
				if src.LastOKAt > 0 {
					lastOK = time.Unix(src.LastOKAt, 0).Format("01-02 15:04")
				}
				due := "立即"
				if src.NextPollAt > now {
					due = (time.Duration(src.NextPollAt-now) * time.Second).String()
				}
				tbl.add(
					strconv.FormatInt(src.ID, 10), src.Name, state,
					fmt.Sprintf("%ds", src.PollIntervalS), lastOK,
					strconv.Itoa(src.ErrorStreak), due,
				)
			}
			return tbl.render(cmd.OutOrStdout())
		},
	}
}

func newSourceRemoveCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "rm <id>",
		Short: "删除订阅源（已入库的帖子保留）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("订阅源 ID 必须是数字: %w", err)
			}
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			if err := a.svc.RemoveSource(cmd.Context(), id); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "已删除订阅源 %d\n", id)
			return nil
		},
	}
}

func newSourceToggleCmd(o *options, enable bool) *cobra.Command {
	use, short := "enable <id>", "启用订阅源"
	if !enable {
		use, short = "disable <id>", "停用订阅源"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("订阅源 ID 必须是数字: %w", err)
			}
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			if err := a.svc.SetSourceEnabled(cmd.Context(), id, enable); err != nil {
				return err
			}
			state := "启用"
			if !enable {
				state = "停用"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "已%s订阅源 %d\n", state, id)
			return nil
		},
	}
}
