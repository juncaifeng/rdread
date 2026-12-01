package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开数据库: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return st
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	v, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Errorf("schema 版本 = %d，期望 1", v)
	}

	// 重复迁移不应报错，也不应重复应用。
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatalf("重复迁移失败: %v", err)
	}
	if v2, _ := st.SchemaVersion(ctx); v2 != v {
		t.Errorf("重复迁移后版本 = %d", v2)
	}
}

func TestSourceLifecycle(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	src := &Source{
		Kind: "subreddit", Name: "r/golang", Spec: `{"subreddit":"golang"}`,
		Enabled: true, Priority: 10, PollIntervalS: 900, BootstrapPages: 3,
	}
	if err := st.CreateSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	if src.ID == 0 {
		t.Fatal("应回填 ID")
	}

	got, err := st.GetSource(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "r/golang" || !got.Enabled || got.Priority != 10 {
		t.Errorf("字段不一致: %+v", got)
	}

	// kind+spec 唯一，重复订阅应失败。
	dup := &Source{Kind: "subreddit", Name: "r/golang", Spec: `{"subreddit":"golang"}`, Enabled: true}
	if err := st.CreateSource(ctx, dup); err == nil {
		t.Error("重复订阅应报错")
	}

	if err := st.DeleteSource(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetSource(ctx, src.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("删除后应返回 ErrNotFound，得到 %v", err)
	}
}

func TestClaimDueSource(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	src := &Source{
		Kind: "subreddit", Name: "r/golang", Spec: `{"subreddit":"golang"}`,
		Enabled: true, Priority: 100, PollIntervalS: 900, BootstrapPages: 1,
	}
	if err := st.CreateSource(ctx, src); err != nil {
		t.Fatal(err)
	}

	now := int64(1_700_000_000)
	claimed, err := st.ClaimDueSource(ctx, now)
	if err != nil {
		t.Fatalf("应能领取到期订阅源: %v", err)
	}
	if claimed.ID != src.ID {
		t.Errorf("领取到 %d，期望 %d", claimed.ID, src.ID)
	}

	// 领取后应预约下次抓取，同一时刻不能再被领取。
	if _, err := st.ClaimDueSource(ctx, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("重复领取应返回 ErrNotFound，得到 %v", err)
	}
	// 到期后可再次领取。
	if _, err := st.ClaimDueSource(ctx, now+901); err != nil {
		t.Errorf("到期后应可领取: %v", err)
	}
}

func TestUpsertPostAndSearch(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	post := &Post{
		ID: "aaa111", Subreddit: "golang", Author: "alice",
		Title: "Go 的并发模型与调度器", SelfText: "聊聊 goroutine 与异步 runtime",
		Permalink: "/r/golang/comments/aaa111", CreatedUTC: 300,
	}
	if err := st.UpsertPost(ctx, post); err != nil {
		t.Fatal(err)
	}

	// 重复 upsert（分数刷新）不应产生第二行。
	post.Score = 99
	if err := st.UpsertPost(ctx, post); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetPost(ctx, "aaa111")
	if err != nil {
		t.Fatal(err)
	}
	if got.Score != 99 {
		t.Errorf("分数 = %d，期望被刷新为 99", got.Score)
	}

	// trigram 全文检索：中文子串与英文子串都要命中。
	for _, q := range []string{"并发模型", "调度器", "goroutine", "runtime"} {
		posts, err := st.ListPosts(ctx, PostFilter{Query: q})
		if err != nil {
			t.Fatalf("检索 %q: %v", q, err)
		}
		if len(posts) != 1 {
			t.Errorf("检索 %q 命中 %d 条，期望 1", q, len(posts))
		}
	}

	// 少于 3 字符时走 LIKE 回退。
	posts, err := st.ListPosts(ctx, PostFilter{Query: "并发"})
	if err != nil {
		t.Fatalf("短查询回退失败: %v", err)
	}
	if len(posts) != 1 {
		t.Errorf("短查询命中 %d 条，期望 1", len(posts))
	}
}

func TestPostReadStateAndStats(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	for _, id := range []string{"p1", "p2"} {
		if err := st.UpsertPost(ctx, &Post{
			ID: id, Subreddit: "golang", Title: "post " + id,
			Permalink: "/r/golang/" + id, CreatedUTC: 100,
		}); err != nil {
			t.Fatal(err)
		}
	}

	if err := st.SetRead(ctx, "p1", true); err != nil {
		t.Fatal(err)
	}

	unread, err := st.ListPosts(ctx, PostFilter{Unread: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(unread) != 1 || unread[0].ID != "p2" {
		t.Errorf("未读列表 = %+v，期望只剩 p2", unread)
	}

	if err := st.SetRead(ctx, "p1", false); err != nil {
		t.Fatal(err)
	}
	if all, _ := st.ListPosts(ctx, PostFilter{Unread: true}); len(all) != 2 {
		t.Errorf("取消已读后未读数 = %d，期望 2", len(all))
	}

	if err := st.SetRead(ctx, "missing", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("不存在的帖子应返回 ErrNotFound，得到 %v", err)
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Posts != 2 {
		t.Errorf("帖子数 = %d", stats.Posts)
	}
}
