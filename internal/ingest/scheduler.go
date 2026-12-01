package ingest

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/juncaifeng/rdread/internal/store"
)

// Scheduler 常驻调度：按"优先级 + 最久未刷"领取到期订阅源。
//
// 调度状态完全落库，因此进程重启不会丢进度；同一时刻由
// ClaimDueSource 的原子 UPDATE 保证不重复领取。
type Scheduler struct {
	ing   *Ingester
	store *store.Store
	tick  time.Duration
	log   *slog.Logger
}

// NewScheduler 构建调度器。
func NewScheduler(st *store.Store, ing *Ingester, tick time.Duration, log *slog.Logger) *Scheduler {
	if tick <= 0 {
		tick = 5 * time.Second
	}
	if log == nil {
		log = slog.Default()
	}
	return &Scheduler{ing: ing, store: st, tick: tick, log: log}
}

// Run 阻塞运行调度循环，直到 ctx 取消。
func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()

	for {
		s.drain(ctx)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// drain 把所有到期的订阅源跑一遍再返回。
func (s *Scheduler) drain(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}

		src, err := s.store.ClaimDueSource(ctx, time.Now().Unix())
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err != nil {
			s.log.Error("领取订阅源失败", "err", err)
			return
		}

		res := s.ing.Poll(ctx, src)
		if res.Err != nil {
			s.log.Warn("抓取失败",
				"source", res.SourceName, "pages", res.Pages,
				"streak", src.ErrorStreak, "err", res.Err)
			continue
		}
		s.log.Info("抓取完成",
			"source", res.SourceName, "pages", res.Pages,
			"seen", res.Seen, "new", res.New, "updated", res.Updated,
			"duration", res.Duration.Round(time.Millisecond))
	}
}
