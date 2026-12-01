package reddit

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

const listingFixture = `{
  "kind": "Listing",
  "data": {
    "after": "t3_ccc333",
    "before": null,
    "children": [
      {
        "kind": "t3",
        "data": {
          "id": "aaa111",
          "name": "t3_aaa111",
          "subreddit": "golang",
          "author": "alice",
          "title": "Go 的并发模型",
          "selftext": "聊聊 goroutine 调度",
          "url": "https://example.com/a",
          "permalink": "/r/golang/comments/aaa111/x/",
          "domain": "self.golang",
          "link_flair_text": "Discussion",
          "is_self": true,
          "over_18": false,
          "stickied": false,
          "score": 120,
          "num_comments": 34,
          "created_utc": 1700000000.0
        }
      },
      { "kind": "t1", "data": { "id": "comment" } },
      {
        "kind": "t3",
        "data": {
          "id": "bbb222",
          "name": "t3_bbb222",
          "subreddit": "golang",
          "author": "bob",
          "title": "A link post",
          "selftext": "",
          "url": "https://go.dev/blog",
          "permalink": "/r/golang/comments/bbb222/y/",
          "domain": "go.dev",
          "is_self": false,
          "over_18": true,
          "stickied": true,
          "score": 5,
          "num_comments": 0,
          "created_utc": 1699999999.0
        }
      }
    ]
  }
}`

func TestDecodeListing(t *testing.T) {
	l, err := decodeListing(strings.NewReader(listingFixture))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}

	if l.After != "t3_ccc333" {
		t.Errorf("After = %q，游标应取自 data.after", l.After)
	}
	// t1 评论节点必须被跳过。
	if len(l.Posts) != 2 {
		t.Fatalf("帖子数 = %d，期望 2（应忽略 t1 节点）", len(l.Posts))
	}

	p := l.Posts[0]
	if p.ID != "aaa111" || p.Name != "t3_aaa111" {
		t.Errorf("id/name = %q/%q", p.ID, p.Name)
	}
	if p.Flair != "Discussion" {
		t.Errorf("flair = %q", p.Flair)
	}
	if p.CreatedUTC != 1700000000 {
		t.Errorf("created_utc = %d", p.CreatedUTC)
	}
	if !p.IsSelf || p.Score != 120 || p.NumComments != 34 {
		t.Errorf("字段映射有误: %+v", p)
	}

	link := l.Posts[1]
	if link.IsSelf {
		t.Error("外链帖 is_self 应为 false")
	}
	if !link.Over18 || !link.Stickied {
		t.Errorf("over_18/stickied 映射有误: %+v", link)
	}
}

func TestLimiterObserve(t *testing.T) {
	l := NewLimiter(60)

	if rem, _ := l.State(); rem != -1 {
		t.Errorf("初始剩余 = %d，应为 -1（未观测）", rem)
	}

	h := http.Header{}
	h.Set("X-Ratelimit-Remaining", "0.0")
	h.Set("X-Ratelimit-Reset", "30")
	l.Observe(h)

	rem, reset := l.State()
	if rem != 0 {
		t.Errorf("剩余 = %d，应能解析靠 0.0 这类浮点字符串", rem)
	}
	if time.Until(reset) <= 0 {
		t.Error("reset 时间应在未来")
	}

	if d := l.ResetDelay(h); d < 30*time.Second {
		t.Errorf("ResetDelay = %v，应不小于 reset 头声明的 30s", d)
	}
}

func TestLimiterIgnoresMissingHeaders(t *testing.T) {
	l := NewLimiter(60)
	l.Observe(http.Header{})
	if rem, _ := l.State(); rem != -1 {
		t.Errorf("缺少响应头时不应改动状态，剩余 = %d", rem)
	}
	// 没有 reset 头时退化为固定等待，不能返回 0 导致死循环。
	if d := l.ResetDelay(http.Header{}); d <= 0 {
		t.Errorf("ResetDelay = %v，应大于 0", d)
	}
}
