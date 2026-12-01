package cli

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

func newSyncCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "sync [source-id]",
		Short: "立即抓取一次（不带 ID 时抓取全部启用的订阅源）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var sourceID int64
			if len(args) == 1 {
				id, err := strconv.ParseInt(args[0], 10, 64)
				if err != nil {
					return fmt.Errorf("订阅源 ID 必须是数字: %w", err)
				}
				sourceID = id
			}

			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			results, err := a.svc.Sync(cmd.Context(), sourceID)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			var failed int
			for _, r := range results {
				if r.Err != nil {
					failed++
					fmt.Fprintf(out, "✗ %-24s 失败：%v\n", r.SourceName, r.Err)
					continue
				}
				fmt.Fprintf(out, "✓ %-24s 新增 %d，更新 %d，扫描 %d，%d 页，耗时 %s\n",
					r.SourceName, r.New, r.Updated, r.Seen, r.Pages, r.Duration.Round(1e6))
			}

			if len(results) == 1 && results[0].Err != nil {
				return results[0].Err
			}
			if failed > 0 {
				fmt.Fprintf(out, "\n%d 个订阅源抓取失败，详情见 rdread doctor\n", failed)
			}
			return nil
		},
	}
}
