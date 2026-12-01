// Package core 是业务门面：CLI、HTTP、MCP 三个入口都只调用这里，
// 避免同一套业务规则出现第二份实现。
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/juncaifeng/rdread/internal/config"
	"github.com/juncaifeng/rdread/internal/ingest"
	"github.com/juncaifeng/rdread/internal/reddit"
	"github.com/juncaifeng/rdread/internal/store"
)

// Service 是业务门面。
type Service struct {
	store  *store.Store
	cfg    *config.Config
	client *reddit.Client
	ing    *ingest.Ingester
}

// New 构建服务。
//
// 即使未配置凭证也会返回可用的 Service（列表/阅读不依赖网络），
// 真正需要抓取时再报 ErrNoToken，这样 doctor 与离线阅读都能工作。
func New(st *store.Store, cfg *config.Config) (*Service, error) {
	client, err := reddit.New(reddit.Options{
		Creds: reddit.Credentials{
			ClientID:     cfg.Reddit.ClientID,
			ClientSecret: cfg.Reddit.ClientSecret,
			Username:     cfg.Reddit.Username,
			Password:     cfg.Reddit.Password,
			UserAgent:    cfg.Reddit.UserAgent,
		},
		Proxy:   cfg.Reddit.Proxy,
		Timeout: time.Duration(cfg.Reddit.TimeoutS) * time.Second,
		QPM:     cfg.Ingest.GlobalQPM,
		Tokens:  tokenAdapter{st: st},
	})
	if err != nil {
		return nil, err
	}

	return &Service{
		store:  st,
		cfg:    cfg,
		client: client,
		ing:    ingest.New(st, client, cfg.Ingest),
	}, nil
}

// Client 暴露 Reddit 客户端，供 doctor 做连通性与授权检查。
func (s *Service) Client() *reddit.Client { return s.client }

// Config 暴露配置。
func (s *Service) Config() *config.Config { return s.cfg }

// Store 暴露存储，供只读查询与统计使用。
func (s *Service) Store() *store.Store { return s.store }

var subredditPattern = regexp.MustCompile(`^[A-Za-z0-9_+]{2,128}$`)

// ParseTarget 把用户输入解析成订阅源定义。
//
// M1 只支持 subreddit（含 a+b 形式的组合路径）；其余类型在 M2 提供。
func ParseTarget(target string) (kind, name, spec string, err error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return "", "", "", errors.New("订阅目标不能为空")
	}
	t = strings.TrimPrefix(t, "https://www.reddit.com")
	t = strings.TrimPrefix(t, "http://www.reddit.com")
	t = strings.TrimPrefix(t, "www.reddit.com")
	t = strings.Trim(t, "/")

	lower := strings.ToLower(t)
	switch {
	case strings.HasPrefix(lower, "u/"):
		return "", "", "", errors.New("用户订阅（u/xxx）将在 M2 提供")
	case strings.HasPrefix(lower, "search:"):
		return "", "", "", errors.New("关键词订阅将在 M2 提供")
	case strings.HasPrefix(lower, "m/"):
		return "", "", "", errors.New("multireddit 订阅将在 M2 提供")
	}

	sub := t
	if strings.HasPrefix(lower, "r/") {
		sub = t[2:]
	}
	if !subredditPattern.MatchString(sub) {
		return "", "", "", fmt.Errorf("非法的 subreddit 名称 %q（只允许字母、数字、下划线与 +）", sub)
	}

	payload, err := json.Marshal(map[string]string{"subreddit": sub})
	if err != nil {
		return "", "", "", err
	}
	return "subreddit", "r/" + sub, string(payload), nil
}

// AddSource 新增一个订阅源。
func (s *Service) AddSource(ctx context.Context, target string) (*store.Source, error) {
	kind, name, spec, err := ParseTarget(target)
	if err != nil {
		return nil, err
	}

	src := &store.Source{
		Kind:           kind,
		Name:           name,
		Spec:           spec,
		Enabled:        true,
		Priority:       100,
		PollIntervalS:  s.cfg.Ingest.DefaultPollIntervalS,
		BootstrapPages: s.cfg.Ingest.BootstrapPages,
		CreatedAt:      time.Now().Unix(),
	}
	if err := s.store.CreateSource(ctx, src); err != nil {
		return nil, err
	}
	return src, nil
}

// ListSources 列出订阅源。
func (s *Service) ListSources(ctx context.Context) ([]*store.Source, error) {
	return s.store.ListSources(ctx)
}

// RemoveSource 删除订阅源。
func (s *Service) RemoveSource(ctx context.Context, id int64) error {
	return s.store.DeleteSource(ctx, id)
}

// SetSourceEnabled 启停订阅源。
func (s *Service) SetSourceEnabled(ctx context.Context, id int64, enabled bool) error {
	return s.store.SetSourceEnabled(ctx, id, enabled)
}

// UpdateSourceParams 更新订阅源的抓取参数。
func (s *Service) UpdateSourceParams(ctx context.Context, src *store.Source) error {
	return s.store.UpdateSourceParams(ctx, src)
}

// Sync 立即抓取。sourceID 为 0 时抓取全部启用的订阅源。
func (s *Service) Sync(ctx context.Context, sourceID int64) ([]ingest.Result, error) {
	if sourceID > 0 {
		src, err := s.store.GetSource(ctx, sourceID)
		if err != nil {
			return nil, err
		}
		return []ingest.Result{s.ing.Poll(ctx, src)}, nil
	}

	sources, err := s.store.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	var results []ingest.Result
	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		results = append(results, s.ing.Poll(ctx, src))
	}
	if len(results) == 0 {
		return nil, errors.New("没有启用的订阅源，先执行 rdread source add r/xxx")
	}
	return results, nil
}

// Ingester 暴露抓取器，供 serve 的调度器复用。
func (s *Service) Ingester() *ingest.Ingester { return s.ing }

// ListPosts 查询帖子。
func (s *Service) ListPosts(ctx context.Context, f store.PostFilter) ([]*store.Post, error) {
	return s.store.ListPosts(ctx, f)
}

// GetPost 取单帖。
func (s *Service) GetPost(ctx context.Context, id string) (*store.Post, error) {
	return s.store.GetPost(ctx, id)
}

// MarkRead 标记已读状态。
func (s *Service) MarkRead(ctx context.Context, id string, read bool) error {
	return s.store.SetRead(ctx, id, read)
}

// Stats 返回汇总数字。
func (s *Service) Stats(ctx context.Context) (store.Stats, error) {
	return s.store.Stats(ctx)
}

// RecentRuns 返回最近的抓取记录。
func (s *Service) RecentRuns(ctx context.Context, limit int) ([]store.Run, error) {
	return s.store.RecentRuns(ctx, limit)
}

// tokenAdapter 把存储层的凭证模型适配成 reddit 包要求的接口，
// 这样 reddit 包不需要依赖 store。
type tokenAdapter struct {
	st *store.Store
}

func (a tokenAdapter) LoadToken(ctx context.Context) (*reddit.Token, error) {
	t, err := a.st.LoadToken(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, reddit.ErrNoToken
	}
	if err != nil {
		return nil, err
	}
	return &reddit.Token{
		ClientID:     t.ClientID,
		ClientSecret: t.ClientSecret,
		Username:     t.Username,
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		ExpiresAt:    t.ExpiresAt,
		Scope:        t.Scope,
	}, nil
}

func (a tokenAdapter) SaveToken(ctx context.Context, t *reddit.Token) error {
	return a.st.SaveToken(ctx, &store.Token{
		ClientID:     t.ClientID,
		ClientSecret: t.ClientSecret,
		Username:     t.Username,
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		ExpiresAt:    t.ExpiresAt,
		Scope:        t.Scope,
	})
}
