// Package ingest 负责增量抓取、游标推进与调度。
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/juncaifeng/rdread/internal/config"
	"github.com/juncaifeng/rdread/internal/reddit"
	"github.com/juncaifeng/rdread/internal/store"
)

// Lister 是抓取所需的只读接口，便于用假实现做单测。
type Lister interface {
	NewPosts(ctx context.Context, subreddit string, limit int, after string) (*reddit.Listing, error)
}

// RateReporter 由真正的客户端实现，用于把额度快照记进抓取流水。
type RateReporter interface {
	LimiterState() (remaining int, reset time.Time)
}

// Result 是一次抓取的统计。
type Result struct {
	SourceID      int64
	SourceName    string
	Pages         int
	Seen          int
	New           int
	Updated       int
	Filtered      int
	Duration      time.Duration
	Err           error
	RateRemaining int
	RateReset     time.Time
	HTTPStatus    int
}

// Ingester 执行单个订阅源的增量抓取。
type Ingester struct {
	store  *store.Store
	lister Lister
	cfg    config.IngestConfig
	now    func() time.Time
}

// New 构建抓取器。
func New(st *store.Store, lister Lister, cfg config.IngestConfig) *Ingester {
	return &Ingester{store: st, lister: lister, cfg: cfg, now: time.Now}
}

type spec struct {
	Subreddit string `json:"subreddit"`
}

func decodeSpec(src *store.Source) (spec, error) {
	var s spec
	if src.Kind != "subreddit" {
		return s, fmt.Errorf("订阅类型 %q 尚未支持（M2 提供用户/搜索/多头订阅）", src.Kind)
	}
	if err := json.Unmarshal([]byte(src.Spec), &s); err != nil {
		return s, fmt.Errorf("解析订阅配置 %s: %w", src.Spec, err)
	}
	if s.Subreddit == "" {
		return s, errors.New("订阅配置缺少 subreddit 字段")
	}
	return s, nil
}

// Poll 抓取一个订阅源并推进游标。
//
// 增量策略：以 cursor_newest_created_utc 为水位线，只处理比水位线更新的帖子；
// 连续遇到已知帖子达到阈值即提前收尾，避免置顶帖造成的整页误判。
func (i *Ingester) Poll(ctx context.Context, src *store.Source) Result {
	started := i.now()
	res := Result{SourceID: src.ID, SourceName: src.Name}

	runID, err := i.store.StartRun(ctx, src.ID, started.Unix())
	if err != nil {
		res.Err = err
		return res
	}

	cursorFloor := src.CursorNewestCreatedUTC
	newestName := src.CursorNewest
	newestCreated := src.CursorNewestCreatedUTC

	var pollErr error
	pages, seen, created, updated := 0, 0, 0, 0

	sp, err := decodeSpec(src)
	if err != nil {
		pollErr = err
	} else {
		pageLimit := 1
		if src.CursorNewest == "" {
			// 新订阅回填，之后转入增量。
			pageLimit = src.BootstrapPages
		}
		if pageLimit <= 0 {
			pageLimit = 1
		}

		streakStop := i.cfg.KnownStreakStop
		if streakStop <= 0 {
			streakStop = 3
		}

		after := ""
		streak := 0

	pages:
		for page := 0; page < pageLimit; page++ {
			listing, err := i.lister.NewPosts(ctx, sp.Subreddit, i.pageSize(), after)
			if err != nil {
				pollErr = err
				break
			}
			pages++
			if len(listing.Posts) == 0 {
				break
			}

			for _, p := range listing.Posts {
				seen++
				// 注意：这里必须用水位线（cursorFloor），不能用在循环中推进的
				// newestCreated，否则同一页里后续的旧帖会被误判为已知。
				if cursorFloor > 0 && p.CreatedUTC <= cursorFloor {
					streak++
					if streak >= streakStop {
						break pages
					}
					continue
				}
				streak = 0

				exists, err := i.store.PostExists(ctx, p.ID)
				if err != nil {
					pollErr = err
					break pages
				}
				if err := i.store.UpsertPost(ctx, toStorePost(p)); err != nil {
					pollErr = err
					break pages
				}
				if exists {
					updated++
				} else {
					created++
				}

				if p.CreatedUTC > newestCreated {
					newestCreated = p.CreatedUTC
					newestName = p.Name
				}
			}

			if listing.After == "" {
				break
			}
			after = listing.After
		}
	}

	now := i.now().Unix()
	if pollErr == nil {
		src.CursorNewest = newestName
		src.CursorNewestCreatedUTC = newestCreated
		src.LastOKAt = now
		src.ErrorStreak = 0
		src.BackoffUntil = 0
	} else {
		src.ErrorStreak++
		src.BackoffUntil = now + backoffSeconds(src.ErrorStreak)
	}
	src.LastRunAt = now
	src.NextPollAt = now + int64(src.PollIntervalS)
	if err := i.store.SaveSourceProgress(ctx, src); err != nil && pollErr == nil {
		pollErr = err
	}

	if rr, ok := i.lister.(RateReporter); ok {
		res.RateRemaining, res.RateReset = rr.LimiterState()
	}
	resetUnix := int64(0)
	if !res.RateReset.IsZero() {
		resetUnix = res.RateReset.Unix()
	}
	res.Pages = pages
	res.Seen = seen
	res.New = created
	res.Updated = updated
	res.Duration = i.now().Sub(started)
	res.Err = pollErr
	res.HTTPStatus = httpStatusOf(pollErr)

	status := "ok"
	switch {
	case pollErr != nil && pages > 0:
		status = "partial"
	case pollErr != nil:
		status = "error"
	}

	if err := i.store.FinishRun(ctx, store.Run{
		ID:                 runID,
		EndedAt:            i.now().Unix(),
		Status:             status,
		HTTPStatus:         res.HTTPStatus,
		Pages:              pages,
		ItemsSeen:          seen,
		ItemsNew:           created,
		ItemsUpdated:       updated,
		RateLimitRemaining: res.RateRemaining,
		RateLimitReset:     resetUnix,
		Error:              errString(pollErr),
	}); err != nil && pollErr == nil {
		res.Err = err
	}

	return res
}

func (i *Ingester) pageSize() int {
	n := i.cfg.ListPageSize
	if n <= 0 || n > 100 {
		return 100
	}
	return n
}

// backoffSeconds 按连续失败次数做指数退避，上限 1 小时。
func backoffSeconds(streak int) int64 {
	if streak <= 0 {
		return 0
	}
	shift := streak - 1
	if shift > 6 {
		shift = 6
	}
	secs := int64(60) << shift
	if secs > 3600 {
		secs = 3600
	}
	return secs
}

func toStorePost(p reddit.Post) *store.Post {
	return &store.Post{
		ID:          p.ID,
		Subreddit:   p.Subreddit,
		Author:      p.Author,
		Title:       p.Title,
		SelfText:    p.SelfText,
		URL:         p.URL,
		Permalink:   p.Permalink,
		Domain:      p.Domain,
		Flair:       p.Flair,
		IsSelf:      p.IsSelf,
		Over18:      p.Over18,
		Stickied:    p.Stickied,
		Score:       p.Score,
		NumComments: p.NumComments,
		CreatedUTC:  p.CreatedUTC,
		FetchedAt:   time.Now().Unix(),
	}
}

func httpStatusOf(err error) int {
	var apiErr *reddit.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status
	}
	return 0
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
