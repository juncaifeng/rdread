package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Token 是 Reddit OAuth 凭证。
//
// 安全说明（设计文档风险项 G）：refresh token 以明文存于 SQLite。
// M1 依赖文件系统权限（Docker 中为 65532 只读自家目录）兜底，
// 后续版本可接 OS keyring。
type Token struct {
	ClientID     string
	ClientSecret string
	Username     string
	AccessToken  string
	RefreshToken string
	ExpiresAt    int64
	Scope        string
}

// LoadToken 读取已保存的凭证，不存在时返回 ErrNotFound。
func (s *Store) LoadToken(ctx context.Context) (*Token, error) {
	var t Token
	err := s.db.QueryRowContext(ctx, `
		SELECT client_id, client_secret, username, access_token, refresh_token, expires_at, scope
		FROM credential WHERE id = 1`).
		Scan(&t.ClientID, &t.ClientSecret, &t.Username, &t.AccessToken, &t.RefreshToken, &t.ExpiresAt, &t.Scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读取凭证: %w", err)
	}
	return &t, nil
}

// SaveToken 覆盖写入凭证。
func (s *Store) SaveToken(ctx context.Context, t *Token) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO credential (id, client_id, client_secret, username, access_token, refresh_token, expires_at, scope)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			client_id = excluded.client_id,
			client_secret = excluded.client_secret,
			username = excluded.username,
			access_token = excluded.access_token,
			refresh_token = excluded.refresh_token,
			expires_at = excluded.expires_at,
			scope = excluded.scope`,
		t.ClientID, t.ClientSecret, t.Username, t.AccessToken, t.RefreshToken, t.ExpiresAt, t.Scope,
	)
	if err != nil {
		return fmt.Errorf("保存凭证: %w", err)
	}
	return nil
}

// DeleteToken 清除凭证（用于切换账号或排查授权问题）。
func (s *Store) DeleteToken(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM credential WHERE id = 1`); err != nil {
		return fmt.Errorf("清除凭证: %w", err)
	}
	return nil
}

// GetKV 读取键值对，不存在时返回空字符串。
func (s *Store) GetKV(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取 kv %s: %w", key, err)
	}
	return v, nil
}

// SetKV 写入键值对。
func (s *Store) SetKV(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO kv (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("写入 kv %s: %w", key, err)
	}
	return nil
}
