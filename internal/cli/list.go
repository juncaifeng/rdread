package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/juncaifeng/rdread/internal/store"
)

func newListCmd(o *options) *cobra.Command {
	var (
		subreddit string
		unread    bool
		starred   bool
		limit     int
		asJSON    bool
	)

	cmd := &cobra.Command{
		Use:   "ls",
		Short: "列出帖子",
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			posts, err := a.svc.ListPosts(cmd.Context(), store.PostFilter{
				Subreddit: subreddit,
				Unread:    unread,
				Starred:   starred,
				Limit:     limit,
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()

			if len(posts) == 0 {
				fmt.Fprintln(out, "没有匹配的帖子。先执行 rdread sync 抓取。")
				return nil
			}

			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(posts)
			}

			tbl := newTable(" ", "ID", "时间", "分数/评论", "标题")
			for _, p := range posts {
				mark := " "
				if !p.Read {
					mark = "*"
				}
				tbl.add(
					mark, p.ID, relativeTime(p.CreatedUTC),
					fmt.Sprintf("%d/%d", p.Score, p.NumComments),
					fmt.Sprintf("%s  [%s]", p.Title, p.Subreddit),
				)
			}
			if err := tbl.render(out); err != nil {
				return err
			}
			fmt.Fprintln(out, "\n* = 未读；rdread read <ID> 阅读")
			return nil
		},
	}

	cmd.Flags().StringVarP(&subreddit, "subreddit", "s", "", "只看某个 subreddit")
	cmd.Flags().BoolVarP(&unread, "unread", "u", false, "只看未读")
	cmd.Flags().BoolVar(&starred, "starred", false, "只看收藏")
	cmd.Flags().IntVarP(&limit, "limit", "n", 20, "条数上限")
	cmd.Flags().BoolVar(&asJSON, "json", false, "输出 JSON")
	return cmd
}

func newReadCmd(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "read <id>",
		Short: "阅读帖子（读完自动标为已读）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			p, err := a.svc.GetPost(cmd.Context(), args[0])
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("找不到帖子 %s，先执行 rdread ls 确认 ID", args[0])
			}
			if err != nil {
				return err
			}

			printPost(cmd, p)

			if !p.Read {
				if err := a.svc.MarkRead(cmd.Context(), p.ID, true); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func newSearchCmd(o *options) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "全文检索标题与正文（中文与英文子串均可）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := openApp(o)
			if err != nil {
				return err
			}
			defer a.close()

			q := strings.Join(args, " ")
			posts, err := a.svc.ListPosts(cmd.Context(), store.PostFilter{Query: q, Limit: limit})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(posts) == 0 {
				fmt.Fprintf(out, "没有命中 %q 的帖子\n", q)
				return nil
			}

			tbl := newTable("ID", "时间", "分数/评论", "标题")
			for _, p := range posts {
				tbl.add(
					p.ID, relativeTime(p.CreatedUTC),
					fmt.Sprintf("%d/%d", p.Score, p.NumComments),
					fmt.Sprintf("%s  [%s]", p.Title, p.Subreddit),
				)
			}
			return tbl.render(out)
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 20, "条数上限")
	return cmd
}

func printPost(cmd *cobra.Command, p *store.Post) {
	out := cmd.OutOrStdout()

	fmt.Fprintln(out, p.Title)
	fmt.Fprintln(out, strings.Repeat("─", min(len([]rune(p.Title)), 72)))

	meta := []string{"r/" + p.Subreddit}
	if p.Author != "" {
		meta = append(meta, "u/"+p.Author)
	}
	meta = append(meta, relativeTime(p.CreatedUTC))
	meta = append(meta, fmt.Sprintf("%d 分", p.Score))
	meta = append(meta, fmt.Sprintf("%d 评论", p.NumComments))
	if p.Flair != "" {
		meta = append(meta, "#"+p.Flair)
	}
	if p.Over18 {
		meta = append(meta, "NSFW")
	}
	fmt.Fprintln(out, strings.Join(meta, " · "))
	fmt.Fprintln(out, "https://www.reddit.com"+p.Permalink)
	fmt.Fprintln(out)

	if p.SelfText != "" {
		fmt.Fprintln(out, p.SelfText)
		fmt.Fprintln(out)
	} else if p.URL != "" && !p.IsSelf {
		fmt.Fprintf(out, "链接：%s\n\n", p.URL)
	}

	fmt.Fprintln(out, "（已标记为已读）")
}

func relativeTime(unix int64) string {
	if unix == 0 {
		return "-"
	}
	d := time.Since(time.Unix(unix, 0))
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	default:
		return time.Unix(unix, 0).Format("2006-01-02")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
