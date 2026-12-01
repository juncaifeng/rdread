package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Post 是一篇帖子（含用户状态）。
type Post struct {
	ID          string `json:"id"`
	Subreddit   string `json:"subreddit"`
	Author      string `json:"author"`
	Title       string `json:"title"`
	SelfText    string `json:"selftext"`
	URL         string `json:"url"`
	Permalink   string `json:"permalink"`
	Domain      string `json:"domain"`
	Flair       string `json:"flair"`
	IsSelf      bool   `json:"is_self"`
	Over18      bool   `json:"over_18"`
	Stickied    bool   `json:"stickied"`
	Score       int    `json:"score"`
	NumComments int    `json:"num_comments"`
	CreatedUTC  int64  `json:"created_utc"`
	FetchedAt   int64  `json:"fetched_at"`
	Read        bool   `json:"read"`
	Starred     bool   `json:"starred"`
}

const postSelect = `
	SELECT p.id, p.subreddit, p.author, p.title, p.selftext, p.url, p.permalink, p.domain,
	       p.flair, p.is_self, p.over_18, p.stickied, p.score, p.num_comments, p.created_utc,
	       p.fetched_at,
	       CASE WHEN ps.read_at IS NULL THEN 0 ELSE 1 END,
	       CASE WHEN ps.starred_at IS NULL THEN 0 ELSE 1 END
	FROM post p
	LEFT JOIN post_state ps ON ps.post_id = p.id`

func scanPost(sc rowScanner) (*Post, error) {
	var (
		p              Post
		isSelf, over18 int
		stickied, read int
		starred        int
	)
	err := sc.Scan(
		&p.ID, &p.Subreddit, &p.Author, &p.Title, &p.SelfText, &p.URL, &p.Permalink, &p.Domain,
		&p.Flair, &isSelf, &over18, &stickied, &p.Score, &p.NumComments, &p.CreatedUTC,
		&p.FetchedAt, &read, &starred,
	)
	if err != nil {
		return nil, err
	}
	p.IsSelf = isSelf != 0
	p.Over18 = over18 != 0
	p.Stickied = stickied != 0
	p.Read = read != 0
	p.Starred = starred != 0
	return &p, nil
}

// PostExists 判断帖子是否已入库。
func (s *Store) PostExists(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM post WHERE id = ?`, id).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("查询帖子 %s: %w", id, err)
	}
	return true, nil
}

// UpsertPost 写入或刷新帖子。
//
// 只刷新易变字段（分数、评论数、置顶），标题与正文视为不可变，
// 避免刷新时覆盖用户的已读状态与本地加工结果。
func (s *Store) UpsertPost(ctx context.Context, p *Post) error {
	if p.FetchedAt == 0 {
		p.FetchedAt = time.Now().Unix()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO post (id, subreddit, author, title, selftext, url, permalink, domain, flair,
		                  is_self, over_18, stickied, score, num_comments, created_utc, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			score        = excluded.score,
			num_comments = excluded.num_comments,
			stickied     = excluded.stickied,
			fetched_at   = excluded.fetched_at`,
		p.ID, p.Subreddit, p.Author, p.Title, p.SelfText, p.URL, p.Permalink, p.Domain, p.Flair,
		boolToInt(p.IsSelf), boolToInt(p.Over18), boolToInt(p.Stickied),
		p.Score, p.NumComments, p.CreatedUTC, p.FetchedAt,
	)
	if err != nil {
		return fmt.Errorf("写入帖子 %s: %w", p.ID, err)
	}
	return nil
}

// GetPost 按 ID 取帖子。
func (s *Store) GetPost(ctx context.Context, id string) (*Post, error) {
	p, err := scanPost(s.db.QueryRowContext(ctx, postSelect+` WHERE p.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读取帖子 %s: %w", id, err)
	}
	return p, nil
}

// PostFilter 是帖子列表的筛选条件。
type PostFilter struct {
	Subreddit string // 留空表示全部
	Unread    bool
	Starred   bool
	Query     string // 全文检索；少于 3 字符时回退 LIKE
	Limit     int
	Offset    int
}

// ListPosts 按筛选条件列出帖子，时间倒序。
func (s *Store) ListPosts(ctx context.Context, f PostFilter) ([]*Post, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	var (
		where []string
		args  []any
	)
	if f.Subreddit != "" {
		where = append(where, `p.subreddit = ?`)
		args = append(args, strings.ToLower(f.Subreddit))
	}
	if f.Unread {
		where = append(where, `ps.read_at IS NULL`)
	}
	if f.Starred {
		where = append(where, `ps.starred_at IS NOT NULL`)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		// trigram 分词器要求查询串至少 3 个字符，太短时退回子串匹配。
		if len([]rune(q)) >= 3 {
			where = append(where, `p.rowid IN (SELECT rowid FROM post_fts WHERE post_fts MATCH ?)`)
			args = append(args, q)
		} else {
			where = append(where, `(p.title LIKE ? OR p.selftext LIKE ?)`)
			like := "%" + q + "%"
			args = append(args, like, like)
		}
	}

	query := postSelect
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY p.created_utc DESC, p.id DESC LIMIT ? OFFSET ?"
	args = append(args, f.Limit, f.Offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("列出帖子: %w", err)
	}
	defer rows.Close()

	var out []*Post
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描帖子: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetRead 标记帖子的已读状态。
func (s *Store) SetRead(ctx context.Context, id string, read bool) error {
	exists, err := s.PostExists(ctx, id)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}

	var at any
	if read {
		at = time.Now().Unix()
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO post_state (post_id, read_at) VALUES (?, ?)
		ON CONFLICT(post_id) DO UPDATE SET read_at = excluded.read_at`,
		id, at,
	)
	if err != nil {
		return fmt.Errorf("更新帖子 %s 已读状态: %w", id, err)
	}
	return nil
}

// Stats 是列表页需要的汇总数字。
type Stats struct {
	Posts       int `json:"posts"`
	Unread      int `json:"unread"`
	Starred     int `json:"starred"`
	Sources     int `json:"sources"`
	EnabledSrcs int `json:"enabled_sources"`
}

// Stats 统计帖子与订阅源数量。
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	if err := s.db.QueryRowContext(ctx, `
		SELECT
			(SELECT count(*) FROM post),
			(SELECT count(*) FROM post p LEFT JOIN post_state ps ON ps.post_id = p.id WHERE ps.read_at IS NULL),
			(SELECT count(*) FROM post_state WHERE starred_at IS NOT NULL),
			(SELECT count(*) FROM source),
			(SELECT count(*) FROM source WHERE enabled = 1)
	`).Scan(&st.Posts, &st.Unread, &st.Starred, &st.Sources, &st.EnabledSrcs); err != nil {
		return st, fmt.Errorf("统计: %w", err)
	}
	return st, nil
}
