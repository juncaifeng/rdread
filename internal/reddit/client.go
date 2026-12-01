package reddit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// 默认端点。
const (
	defaultBaseURL  = "https://oauth.reddit.com"
	defaultTokenURL = "https://www.reddit.com/api/v1/access_token"
)

// Options 是客户端构建参数。
type Options struct {
	Creds      Credentials
	Proxy      string
	Timeout    time.Duration
	QPM        int
	Tokens     TokenStore
	BaseURL    string
	TokenURL   string
	HTTPClient *http.Client // 测试注入用
}

// Client 是 Reddit API 客户端。
type Client struct {
	creds    Credentials
	http     *http.Client
	limiter  *Limiter
	tokens   TokenStore
	baseURL  string
	tokenURL string

	tokenMu sync.Mutex
	token   *Token
}

// New 构建客户端。
func New(o Options) (*Client, error) {
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	if o.BaseURL == "" {
		o.BaseURL = defaultBaseURL
	}
	if o.TokenURL == "" {
		o.TokenURL = defaultTokenURL
	}

	hc := o.HTTPClient
	if hc == nil {
		proxyFn := http.ProxyFromEnvironment
		if o.Proxy != "" {
			pu, err := url.Parse(o.Proxy)
			if err != nil {
				return nil, fmt.Errorf("代理地址非法 %q: %w", o.Proxy, err)
			}
			proxyFn = http.ProxyURL(pu)
		}
		hc = &http.Client{
			Timeout: o.Timeout,
			Transport: &http.Transport{
				Proxy:                 proxyFn,
				DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 20 * time.Second,
				MaxIdleConnsPerHost:   4,
			},
		}
	}

	return &Client{
		creds:    o.Creds,
		http:     hc,
		limiter:  NewLimiter(o.QPM),
		tokens:   o.Tokens,
		baseURL:  o.BaseURL,
		tokenURL: o.TokenURL,
	}, nil
}

func (c *Client) userAgent() string {
	if c.creds.UserAgent == "" {
		return "rdread/0.1.0"
	}
	return c.creds.UserAgent
}

// LimiterState 暴露当前额度快照。
func (c *Client) LimiterState() (remaining int, reset time.Time) {
	return c.limiter.State()
}

// NewPosts 拉取某 subreddit 的 /new 列表。
func (c *Client) NewPosts(ctx context.Context, subreddit string, limit int, after string) (*Listing, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	u := fmt.Sprintf("%s/r/%s/new?limit=%d&raw_json=1", c.baseURL, url.PathEscape(subreddit), limit)
	if after != "" {
		u += "&after=" + url.QueryEscape(after)
	}

	resp, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	listing, err := decodeListing(resp.Body)
	if err != nil {
		return nil, err
	}
	return listing, nil
}

// Me 返回当前授权账号，用于验证凭证是否可用。
func (c *Client) Me(ctx context.Context) (*Me, error) {
	resp, err := c.get(ctx, c.baseURL+"/api/v1/me")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var me Me
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		return nil, fmt.Errorf("解析 /api/v1/me: %w", err)
	}
	return &me, nil
}

const maxAttempts = 3

// get 发起带鉴权、限速与重试的 GET。
func (c *Client) get(ctx context.Context, u string) (*http.Response, error) {
	var lastErr error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, err
		}

		token, err := c.AccessToken(ctx)
		if err != nil {
			return nil, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, fmt.Errorf("构造请求: %w", err)
		}
		req.Header.Set("User-Agent", c.userAgent())
		req.Header.Set("Authorization", "bearer "+token)
		req.Header.Set("Accept", "application/json")

		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("请求 Reddit（检查网络或代理）: %w", err)
		}
		c.limiter.Observe(resp.Header)

		switch {
		case resp.StatusCode == http.StatusOK:
			return resp, nil

		case resp.StatusCode == http.StatusUnauthorized:
			// access token 可能刚过期，作废后重试一次。
			drain(resp.Body)
			c.invalidateToken()
			lastErr = &APIError{Status: resp.StatusCode, Body: "凭证失效，已尝试重新获取"}

		case resp.StatusCode == http.StatusTooManyRequests:
			delay := c.limiter.ResetDelay(resp.Header)
			drain(resp.Body)
			lastErr = &APIError{Status: resp.StatusCode, Body: "触发限流"}
			if attempt == maxAttempts {
				break
			}
			if err := sleepCtx(ctx, delay); err != nil {
				return nil, err
			}
			continue

		case resp.StatusCode >= 500:
			drain(resp.Body)
			lastErr = &APIError{Status: resp.StatusCode, Body: "Reddit 服务端错误"}
			if attempt == maxAttempts {
				break
			}
			if err := sleepCtx(ctx, time.Duration(attempt)*2*time.Second); err != nil {
				return nil, err
			}
			continue

		default:
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			resp.Body.Close()
			return nil, &APIError{Status: resp.StatusCode, Body: truncate(string(body), 300)}
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("请求重试 %d 次后仍失败", maxAttempts)
	}
	return nil, lastErr
}

func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 1<<14))
	_ = body.Close()
}
