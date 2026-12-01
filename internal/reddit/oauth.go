package reddit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrNoToken 表示尚未授权：既无 access token，也无 refresh token 且未配置密码。
var ErrNoToken = errors.New("尚未完成 Reddit 授权：请在配置中填写 client_id/client_secret/username/password")

// Token 是 Reddit OAuth 凭证。
type Token struct {
	ClientID     string
	ClientSecret string
	Username     string
	AccessToken  string
	RefreshToken string
	ExpiresAt    int64 // Unix 秒
	Scope        string
}

func (t *Token) valid() bool {
	return t != nil && t.AccessToken != "" && time.Now().Unix() < t.ExpiresAt-60
}

// TokenStore 负责凭证持久化，由调用方实现，避免 reddit 包依赖存储层。
type TokenStore interface {
	LoadToken(ctx context.Context) (*Token, error)
	SaveToken(ctx context.Context, t *Token) error
}

// Credentials 是 Reddit 应用凭证与账号。
type Credentials struct {
	ClientID     string
	ClientSecret string
	Username     string
	Password     string
	UserAgent    string
}

type tokenPayload struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

// AccessToken 返回可用的 access token，必要时自动刷新或首次授权。
func (c *Client) AccessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	if err := c.loadTokenLocked(ctx); err != nil {
		return "", err
	}
	if c.token.valid() {
		return c.token.AccessToken, nil
	}
	if err := c.fetchTokenLocked(ctx); err != nil {
		return "", err
	}
	return c.token.AccessToken, nil
}

func (c *Client) loadTokenLocked(ctx context.Context) error {
	if c.token != nil {
		return nil
	}
	if c.tokens == nil {
		c.token = &Token{}
		return nil
	}
	t, err := c.tokens.LoadToken(ctx)
	switch {
	case err == nil && t != nil:
		c.token = t
	case errors.Is(err, ErrNoToken):
		c.token = &Token{}
	default:
		return fmt.Errorf("读取已保存的凭证: %w", err)
	}
	return nil
}

// invalidateToken 让下次 AccessToken 强制刷新（用于 401）。
func (c *Client) invalidateToken() {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token != nil {
		c.token.ExpiresAt = 0
	}
}

func (c *Client) fetchTokenLocked(ctx context.Context) error {
	form := url.Values{}
	refreshToken := ""
	if c.token != nil {
		refreshToken = c.token.RefreshToken
	}

	if refreshToken != "" {
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", refreshToken)
	} else {
		if c.creds.Username == "" || c.creds.Password == "" {
			return ErrNoToken
		}
		// duration=permanent 才会返回 refresh_token，否则每次都要用密码换。
		form.Set("grant_type", "password")
		form.Set("username", c.creds.Username)
		form.Set("password", c.creds.Password)
		form.Set("duration", "permanent")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("构造 token 请求: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", c.userAgent())
	req.SetBasicAuth(c.creds.ClientID, c.creds.ClientSecret)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("申请 Reddit token（检查网络或代理）: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return fmt.Errorf("读取 token 响应: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return &APIError{Status: resp.StatusCode, Body: truncate(string(body), 300)}
	}

	var payload tokenPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return fmt.Errorf("解析 token 响应: %w", err)
	}
	if payload.AccessToken == "" {
		msg := payload.Error
		if msg == "" {
			msg = truncate(string(body), 300)
		}
		return fmt.Errorf("未从 Reddit 拿到 access_token（%s）", msg)
	}

	tok := &Token{
		ClientID:     c.creds.ClientID,
		ClientSecret: c.creds.ClientSecret,
		Username:     c.creds.Username,
		AccessToken:  payload.AccessToken,
		ExpiresAt:    time.Now().Unix() + payload.ExpiresIn,
		Scope:        payload.Scope,
	}
	// 刷新响应通常不返回 refresh_token，沿用旧的，否则下次就得重新输密码。
	if payload.RefreshToken != "" {
		tok.RefreshToken = payload.RefreshToken
	} else {
		tok.RefreshToken = refreshToken
	}

	c.token = tok
	if c.tokens != nil {
		if err := c.tokens.SaveToken(ctx, tok); err != nil {
			return fmt.Errorf("保存凭证: %w", err)
		}
	}
	return nil
}

// TokenInfo 返回当前持有的 token 摘要，供 doctor 展示（不暴露完整值）。
func (c *Client) TokenInfo() (hasRefresh bool, expiresAt time.Time) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token == nil {
		return false, time.Time{}
	}
	return c.token.RefreshToken != "", time.Unix(c.token.ExpiresAt, 0)
}

// APIError 表示 Reddit 返回的非 2xx 响应。
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("Reddit 返回 HTTP %d", e.Status)
	}
	return fmt.Sprintf("Reddit 返回 HTTP %d: %s", e.Status, e.Body)
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
