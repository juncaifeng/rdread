package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Run 是一次抓取的执行记录，是 Web 可观测面板的数据来源。
type Run struct {
	ID                 int64  `json:"id"`
	SourceID           int64  `json:"source_id"`
	StartedAt          int64  `json:"started_at"`
	EndedAt            int64  `json:"ended_at"`
	Status             string `json:"status"` // running|ok|partial|error|skipped
	HTTPStatus         int    `json:"http_status"`
	Pages              int    `json:"pages"`
	ItemsSeen          int    `json:"items_seen"`
	ItemsNew           int    `json:"items_new"`
	ItemsUpdated       int    `json:"items_updated"`
	ItemsFiltered      int    `json:"items_filtered"`
	RateLimitRemaining int    `json:"ratelimit_remaining"`
	RateLimitReset     int64  `json:"ratelimit_reset"`
	Error              string `json:"error"`
}

// StartRun 记录一次抓取开始，返回记录 ID。
func (s *Store) StartRun(ctx context.Context, sourceID, startedAt int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO fetch_run (source_id, started_at, status) VALUES (?, ?, 'running')`,
		sourceID, startedAt)
	if err != nil {
		return 0, fmt.Errorf("记录抓取开始: %w", err)
	}
	return res.LastInsertId()
}

// FinishRun 覆盖写入一次抓取的结果。
func (s *Store) FinishRun(ctx context.Context, r Run) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE fetch_run SET
			ended_at = ?, status = ?, http_status = ?, pages = ?, items_seen = ?,
			items_new = ?, items_updated = ?, items_filtered = ?,
			ratelimit_remaining = ?, ratelimit_reset = ?, error = ?
		WHERE id = ?`,
		r.EndedAt, r.Status, r.HTTPStatus, r.Pages, r.ItemsSeen,
		r.ItemsNew, r.ItemsUpdated, r.ItemsFiltered,
		r.RateLimitRemaining, r.RateLimitReset, nullStr(r.Error),
		r.ID,
	)
	if err != nil {
		return fmt.Errorf("记录抓取结果 %d: %w", r.ID, err)
	}
	return nil
}

// RecentRuns 返回最近的抓取记录。
func (s *Store) RecentRuns(ctx context.Context, limit int) ([]Run, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, COALESCE(source_id, 0), started_at, COALESCE(ended_at, 0), status, http_status,
		       pages, items_seen, items_new, items_updated, items_filtered,
		       ratelimit_remaining, ratelimit_reset, COALESCE(error, '')
		FROM fetch_run ORDER BY started_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("读取抓取记录: %w", err)
	}
	defer rows.Close()

	var out []Run
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.ID, &r.SourceID, &r.StartedAt, &r.EndedAt, &r.Status, &r.HTTPStatus,
			&r.Pages, &r.ItemsSeen, &r.ItemsNew, &r.ItemsUpdated, &r.ItemsFiltered,
			&r.RateLimitRemaining, &r.RateLimitReset, &r.Error); err != nil {
			return nil, fmt.Errorf("扫描抓取记录: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func nullStr(v string) any {
	if v == "" {
		return sql.NullString{}
	}
	return v
}
