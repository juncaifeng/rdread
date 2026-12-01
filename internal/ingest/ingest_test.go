package ingest

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/juncaifeng/rdread/internal/config"
	"github.com/juncaifeng/rdread/internal/reddit"
	"github.com/juncaifeng/rdread/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开测试库: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return st
}

// fakeLister 按调用次数依次返回预设的页，用于验证分页与游标行为。
type fakeLister struct {
	pages  [][]reddit.Post
	err    error
	calls  int
	afters []string
}

func (f *fakeLister) NewPosts(_ context.Context, _ string, _ int, after string) (*reddit.Listing, error) {
	f.calls++
	f.afters = append(f.afters, after)
	if f.err != nil {
		return nil, f.err
	}
	idx := f.calls - 1
	if idx >= len(f.pages) {
		return &reddit.Listing{}, nil
	}
	next := ""
	if idx+1 < len(f.pages) {
		next = "t3_next"
	}
	return &reddit.Listing{After: next, Posts: f.pages[idx]}, nil
}

func mkPost(id string, created int64) reddit.Post {
	return reddit.Post{
		ID:         id,
		Name:       "t3_" + id,
		Subreddit:  "golang",
		Title:      "post " + id,
		Permalink:  "/r/golang/comments/" + id,
		CreatedUTC: created,
	}
}

func newSource(t *testing.T, st *store.Store) *store.Source {
	t.Helper()
	src := &store.Source{
		Kind:           "subreddit",
		Name:           "r/golang",
		Spec:           `{"subreddit":"golang"}`,
		Enabled:        true,
		Priority:       100,
		PollIntervalS:  900,
		BootstrapPages: 2,
	}
	if err := st.CreateSource(context.Background(), src); err != nil {
		t.Fatalf("创建订阅源: %v", err)
	}
	return src
}

func newIngester(st *store.Store, lister Lister) *Ingester {
	return New(st, lister, config.IngestConfig{
		KnownStreakStop: 3,
		BootstrapPages:  2,
		ListPageSize:    100,
	})
}

func TestPollBootstrapFetchesAllPages(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	src := newSource(t, st)

	lister := &fakeLister{pages: [][]reddit.Post{
		{mkPost("p1", 300), mkPost("p2", 200)},
		{mkPost("p3", 100)},
	}}

	res := newIngester(st, lister).Poll(ctx, src)
	if res.Err != nil {
		t.Fatalf("抓取失败: %v", res.Err)
	}
	if res.Pages != 2 {
		t.Errorf("页数 = %d，新订阅应按 bootstrap_pages 回填", res.Pages)
	}
	if res.New != 3 {
		t.Errorf("新增 = %d，期望 3", res.New)
	}

	// 游标必须落在最新的那篇，且持久化到库。
	saved, err := st.GetSource(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.CursorNewest != "t3_p1" || saved.CursorNewestCreatedUTC != 300 {
		t.Errorf("游标 = %q/%d，期望 t3_p1/300",
			saved.CursorNewest, saved.CursorNewestCreatedUTC)
	}
	if saved.LastOKAt == 0 {
		t.Error("成功后应记录 last_ok_at")
	}
}

func TestPollIncrementalOnlyTakesNewer(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	src := newSource(t, st)

	// 第一次：回填两篇
	first := &fakeLister{pages: [][]reddit.Post{{mkPost("p1", 300), mkPost("p2", 200)}}}
	if res := newIngester(st, first).Poll(ctx, src); res.New != 2 {
		t.Fatalf("首次新增 = %d，期望 2（err=%v）", res.New, res.Err)
	}

	// 第二次：只有 p0 比水位线新，其余应被跳过
	second := &fakeLister{pages: [][]reddit.Post{{
		mkPost("p0", 400), mkPost("p2", 200), mkPost("p3", 150),
	}}}
	res := newIngester(st, second).Poll(ctx, src)
	if res.Err != nil {
		t.Fatalf("抓取失败: %v", res.Err)
	}
	if res.New != 1 {
		t.Errorf("新增 = %d，期望只有 p0", res.New)
	}
	if src.CursorNewestCreatedUTC != 400 {
		t.Errorf("游标 = %d，期望推进到 400", src.CursorNewestCreatedUTC)
	}
}

func TestPollStopsAfterKnownStreak(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	src := newSource(t, st)
	src.CursorNewest = "t3_seed"
	src.CursorNewestCreatedUTC = 300

	// 一整页都是旧帖：应在连续命中阈值后提前收尾，不必扫完。
	old := make([]reddit.Post, 10)
	for i := range old {
		old[i] = mkPost("old"+string(rune('a'+i)), int64(299-i))
	}
	lister := &fakeLister{pages: [][]reddit.Post{old}}

	res := newIngester(st, lister).Poll(ctx, src)
	if res.New != 0 {
		t.Errorf("新增 = %d，旧帖不应入库", res.New)
	}
	if res.Seen != 3 {
		t.Errorf("扫描 = %d，期望在连续 3 条已知后停止", res.Seen)
	}
	if src.CursorNewestCreatedUTC != 300 {
		t.Errorf("游标 = %d，无新帖时不应变化", src.CursorNewestCreatedUTC)
	}
}

func TestPollErrorSetsBackoffAndRunRecord(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	src := newSource(t, st)

	lister := &fakeLister{err: errors.New("connection refused")}
	res := newIngester(st, lister).Poll(ctx, src)

	if res.Err == nil {
		t.Fatal("应返回错误")
	}
	if src.ErrorStreak != 1 {
		t.Errorf("连续失败数 = %d，期望 1", src.ErrorStreak)
	}
	if src.BackoffUntil == 0 {
		t.Error("失败后应设置退避截止时间")
	}
	if src.LastOKAt != 0 {
		t.Error("失败不应更新 last_ok_at")
	}

	runs, err := st.RecentRuns(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) == 0 || runs[0].Status != "error" {
		t.Errorf("抓取流水状态 = %q，期望 error", runs[0].Status)
	}
}

func TestPollUnsupportedKind(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)

	src := &store.Source{
		Kind: "search", Name: "search:rust", Spec: `{"query":"rust"}`,
		Enabled: true, PollIntervalS: 900, BootstrapPages: 1,
	}
	if err := st.CreateSource(ctx, src); err != nil {
		t.Fatal(err)
	}

	res := newIngester(st, &fakeLister{}).Poll(ctx, src)
	if res.Err == nil {
		t.Fatal("M1 未支持的订阅类型应明确报错")
	}
}
