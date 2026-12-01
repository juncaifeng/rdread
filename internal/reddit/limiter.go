package reddit

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter 是全局请求限速器。
//
// Reddit 的配额按 OAuth client 计（非商业用途约 100 QPM），所以整个进程
// 共用一个实例，不按订阅源拆分。除了自我限速，还会用响应头里的
// X-Ratelimit-Remaining / X-Ratelimit-Reset 动态校正，避免把配额打穿。
type Limiter struct {
	mu        sync.Mutex
	lim       *rate.Limiter
	remaining int // -1 表示尚未观测到
	resetAt   time.Time
}

// NewLimiter 以每分钟 qpm 次创建限速器。
func NewLimiter(qpm int) *Limiter {
	if qpm <= 0 {
		qpm = 60
	}
	// burst 保持 1，让请求严格排队；并发抓取本身没有收益，只会撞限流。
	return &Limiter{
		lim:       rate.NewLimiter(rate.Limit(float64(qpm)/60.0), 1),
		remaining: -1,
	}
}

// Wait 阻塞直到允许发起下一次请求。
func (l *Limiter) Wait(ctx context.Context) error {
	if d := l.pendingResetWait(); d > 0 {
		if err := sleepCtx(ctx, d); err != nil {
			return err
		}
	}
	return l.lim.Wait(ctx)
}

func (l *Limiter) pendingResetWait() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.remaining == 0 {
		if d := time.Until(l.resetAt); d > 0 {
			return d
		}
	}
	return 0
}

// Observe 用响应头校正本地状态。
func (l *Limiter) Observe(h http.Header) {
	remaining, ok := parseIntHeader(h, "X-Ratelimit-Remaining")
	if !ok {
		return
	}
	reset, hasReset := parseIntHeader(h, "X-Ratelimit-Reset")

	l.mu.Lock()
	defer l.mu.Unlock()
	l.remaining = remaining
	if hasReset {
		l.resetAt = time.Now().Add(time.Duration(reset) * time.Second)
	}
}

// ResetDelay 返回 429 响应时应当等待的时长。
func (l *Limiter) ResetDelay(h http.Header) time.Duration {
	if reset, ok := parseIntHeader(h, "X-Ratelimit-Reset"); ok && reset > 0 {
		return time.Duration(reset)*time.Second + time.Second
	}
	return time.Minute
}

// State 返回当前额度快照，-1 表示尚未观测。
func (l *Limiter) State() (remaining int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.remaining, l.resetAt
}

func parseIntHeader(h http.Header, key string) (int, bool) {
	v := h.Get(key)
	if v == "" {
		return 0, false
	}
	// Reddit 会返回 "0.0" 这类浮点字符串。
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false
	}
	return int(f), true
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
