package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound 表示记录不存在。
var ErrNotFound = errors.New("记录不存在")

const sourceColumns = `id, kind, name, spec, enabled, priority, poll_interval_s, bootstrap_pages,
	next_poll_at, cursor_newest, cursor_newest_created_utc, last_run_at, last_ok_at,
	error_streak, backoff_until, created_at`

// Source 是一个订阅源。
type Source struct {
	ID                     int64  `json:"id"`
	Kind                   string `json:"kind"`
	Name                   string `json:"name"`
	Spec                   string `json:"spec"`
	Enabled                bool   `json:"enabled"`
	Priority               int    `json:"priority"`
	PollIntervalS          int    `json:"poll_interval_s"`
	BootstrapPages         int    `json:"bootstrap_pages"`
	NextPollAt             int64  `json:"next_poll_at"`
	CursorNewest           string `json:"cursor_newest"`
	CursorNewestCreatedUTC int64  `json:"cursor_newest_created_utc"`
	LastRunAt              int64  `json:"last_run_at"`
	LastOKAt               int64  `json:"last_ok_at"`
	ErrorStreak            int    `json:"error_streak"`
	BackoffUntil           int64  `json:"backoff_until"`
	CreatedAt              int64  `json:"created_at"`
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSource(sc rowScanner) (*Source, error) {
	var (
		s       Source
		enabled int
		lastRun sql.NullInt64
		lastOK  sql.NullInt64
	)
	err := sc.Scan(
		&s.ID, &s.Kind, &s.Name, &s.Spec, &enabled, &s.Priority, &s.PollIntervalS,
		&s.BootstrapPages, &s.NextPollAt, &s.CursorNewest, &s.CursorNewestCreatedUTC,
		&lastRun, &lastOK, &s.ErrorStreak, &s.BackoffUntil, &s.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	s.Enabled = enabled != 0
	s.LastRunAt = lastRun.Int64
	s.LastOKAt = lastOK.Int64
	return &s, nil
}

// CreateSource 插入订阅源并回填 ID。
func (s *Store) CreateSource(ctx context.Context, src *Source) error {
	if src.CreatedAt == 0 {
		src.CreatedAt = time.Now().Unix()
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO source (kind, name, spec, enabled, priority, poll_interval_s, bootstrap_pages,
		                    next_poll_at, cursor_newest, cursor_newest_created_utc,
		                    error_streak, backoff_until, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		src.Kind, src.Name, src.Spec, boolToInt(src.Enabled), src.Priority, src.PollIntervalS,
		src.BootstrapPages, src.NextPollAt, src.CursorNewest, src.CursorNewestCreatedUTC,
		src.ErrorStreak, src.BackoffUntil, src.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("新增订阅源 %s: %w", src.Name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("读取订阅源 ID: %w", err)
	}
	src.ID = id
	return nil
}

// ListSources 按优先级列出所有订阅源。
func (s *Store) ListSources(ctx context.Context) ([]*Source, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+sourceColumns+` FROM source ORDER BY priority ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("列出订阅源: %w", err)
	}
	defer rows.Close()

	var out []*Source
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描订阅源: %w", err)
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

// GetSource 按 ID 取订阅源。
func (s *Store) GetSource(ctx context.Context, id int64) (*Source, error) {
	src, err := scanSource(s.db.QueryRowContext(ctx,
		`SELECT `+sourceColumns+` FROM source WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读取订阅源 %d: %w", id, err)
	}
	return src, nil
}

// DeleteSource 删除订阅源（帖子本身保留）。
func (s *Store) DeleteSource(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM source WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("删除订阅源 %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimDueSource 以"最久未刷 + 优先级"领取一个到期订阅源，并预约下次抓取时间。
//
// 调度状态完全落库，因此进程重启不会丢失；将来多进程也不会重复领取。
func (s *Store) ClaimDueSource(ctx context.Context, now int64) (*Source, error) {
	src, err := scanSource(s.db.QueryRowContext(ctx, `
		UPDATE source SET next_poll_at = ? + poll_interval_s
		WHERE id = (
			SELECT id FROM source
			WHERE enabled = 1 AND backoff_until <= ? AND next_poll_at <= ?
			ORDER BY priority ASC, next_poll_at ASC
			LIMIT 1
		)
		RETURNING `+sourceColumns, now, now, now))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("领取到期订阅源: %w", err)
	}
	return src, nil
}

// SaveSourceProgress 保存一次抓取后的游标与健康状态。
func (s *Store) SaveSourceProgress(ctx context.Context, src *Source) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE source SET
			next_poll_at = ?, cursor_newest = ?, cursor_newest_created_utc = ?,
			last_run_at = ?, last_ok_at = ?, error_streak = ?, backoff_until = ?
		WHERE id = ?`,
		src.NextPollAt, src.CursorNewest, src.CursorNewestCreatedUTC,
		nullInt(src.LastRunAt), nullInt(src.LastOKAt), src.ErrorStreak, src.BackoffUntil,
		src.ID,
	)
	if err != nil {
		return fmt.Errorf("保存订阅源进度 %d: %w", src.ID, err)
	}
	return nil
}

// SetSourceEnabled 启停订阅源。
func (s *Store) SetSourceEnabled(ctx context.Context, id int64, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE source SET enabled = ? WHERE id = ?`, boolToInt(enabled), id)
	if err != nil {
		return fmt.Errorf("更新订阅源状态 %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateSourceParams 更新订阅源的抓取参数（间隔、优先级、启停）。
func (s *Store) UpdateSourceParams(ctx context.Context, src *Source) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE source SET poll_interval_s = ?, priority = ?, enabled = ? WHERE id = ?`,
		src.PollIntervalS, src.Priority, boolToInt(src.Enabled), src.ID)
	if err != nil {
		return fmt.Errorf("更新订阅源参数 %d: %w", src.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}
