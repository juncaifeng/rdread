// Package config 负责配置文件的加载、默认值与环境变量覆盖。
//
// 优先级：内置默认值 < config.toml < 环境变量。凭证类配置推荐走环境变量，
// 避免明文进仓库或镜像。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config 是进程级配置。
type Config struct {
	DataDir string       `toml:"data_dir"`
	Server  ServerConfig `toml:"server"`
	Reddit  RedditConfig `toml:"reddit"`
	Ingest  IngestConfig `toml:"ingest"`
	Media   MediaConfig  `toml:"media"`
}

// ServerConfig 是 HTTP 服务配置。
type ServerConfig struct {
	Addr         string `toml:"addr"`
	InsecureBind bool   `toml:"insecure_bind"`
}

// RedditConfig 是 Reddit OAuth 与网络配置。
type RedditConfig struct {
	ClientID     string `toml:"client_id"`
	ClientSecret string `toml:"client_secret"`
	Username     string `toml:"username"`
	Password     string `toml:"password"`
	UserAgent    string `toml:"user_agent"`
	Proxy        string `toml:"proxy"`
	TimeoutS     int    `toml:"timeout_s"`
}

// Configured 表示是否具备首次授权的凭证。
// 已有 refresh token 时（见 credential 表）即使没填密码也能工作，
// 那种情况由 reddit 客户端在运行时判断，这里只做静态检查。
func (r RedditConfig) Configured() bool {
	return r.ClientID != "" && r.ClientSecret != "" && r.Username != "" && r.Password != ""
}

// IngestConfig 是抓取调度配置。
type IngestConfig struct {
	GlobalQPM            int `toml:"global_qpm"`
	SchedulerTickS       int `toml:"scheduler_tick_s"`
	DefaultPollIntervalS int `toml:"default_poll_interval_s"`
	BootstrapPages       int `toml:"bootstrap_pages"`
	KnownStreakStop      int `toml:"known_streak_stop"`
	ScoreRefreshWindowH  int `toml:"score_refresh_window_h"`
	ScoreRefreshMax      int `toml:"score_refresh_max"`
	MaxCommentDepth      int `toml:"max_comment_depth"`
	ListPageSize         int `toml:"list_page_size"`
}

// MediaConfig 是媒体本地化配置（M3 生效）。
type MediaConfig struct {
	Mode     string `toml:"mode"`
	Dir      string `toml:"dir"`
	MaxBytes int64  `toml:"max_bytes"`
	FFmpeg   string `toml:"ffmpeg"`
}

// Default 返回内置默认配置。
func Default() *Config {
	return &Config{
		DataDir: "data",
		Server: ServerConfig{
			Addr: "127.0.0.1:8787",
		},
		Reddit: RedditConfig{
			TimeoutS:  30,
			UserAgent: "windows:rdread:0.1.0 (by /u/CHANGEME)",
		},
		Ingest: IngestConfig{
			GlobalQPM:            90,
			SchedulerTickS:       5,
			DefaultPollIntervalS: 900,
			BootstrapPages:       3,
			KnownStreakStop:      3,
			ScoreRefreshWindowH:  24,
			ScoreRefreshMax:      5,
			MaxCommentDepth:      3,
			ListPageSize:         100,
		},
		Media: MediaConfig{
			Mode:     "on_demand",
			MaxBytes: 20 << 30,
		},
	}
}

// Load 读取配置文件并应用默认值与环境变量。
// path 为空或文件不存在时只使用默认值与环境变量。
func Load(path string) (*Config, error) {
	c := Default()

	if path != "" {
		if _, err := os.Stat(path); err == nil {
			md, err := toml.DecodeFile(path, c)
			if err != nil {
				return nil, fmt.Errorf("解析配置 %s: %w", path, err)
			}
			if undecoded := md.Undecoded(); len(undecoded) > 0 {
				// 拼错字段名是最常见的配置事故，直接报错而不是静默忽略。
				keys := make([]string, 0, len(undecoded))
				for _, k := range undecoded {
					keys = append(keys, k.String())
				}
				return nil, fmt.Errorf("配置 %s 含未知字段: %s", path, strings.Join(keys, ", "))
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("读取配置 %s: %w", path, err)
		}
	}

	applyEnv(c)
	c.normalize()
	return c, nil
}

func (c *Config) normalize() {
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	if c.Server.Addr == "" {
		c.Server.Addr = "127.0.0.1:8787"
	}
	if c.Reddit.TimeoutS <= 0 {
		c.Reddit.TimeoutS = 30
	}
	if c.Ingest.GlobalQPM <= 0 {
		c.Ingest.GlobalQPM = 90
	}
	if c.Ingest.SchedulerTickS <= 0 {
		c.Ingest.SchedulerTickS = 5
	}
	if c.Ingest.DefaultPollIntervalS <= 0 {
		c.Ingest.DefaultPollIntervalS = 900
	}
	if c.Ingest.BootstrapPages <= 0 {
		c.Ingest.BootstrapPages = 1
	}
	if c.Ingest.KnownStreakStop <= 0 {
		c.Ingest.KnownStreakStop = 3
	}
	if c.Ingest.ListPageSize <= 0 || c.Ingest.ListPageSize > 100 {
		c.Ingest.ListPageSize = 100
	}
	if c.Media.Dir == "" {
		c.Media.Dir = filepath.Join(c.DataDir, "media")
	}
}

// applyEnv 逐项覆盖敏感或环境相关的配置。
func applyEnv(c *Config) {
	setStr(&c.DataDir, "RDRREAD_DATA_DIR")
	setStr(&c.Server.Addr, "RDRREAD_SERVER_ADDR")
	setBool(&c.Server.InsecureBind, "RDRREAD_INSECURE_BIND")

	setStr(&c.Reddit.ClientID, "RDRREAD_REDDIT_CLIENT_ID")
	setStr(&c.Reddit.ClientSecret, "RDRREAD_REDDIT_CLIENT_SECRET")
	setStr(&c.Reddit.Username, "RDRREAD_REDDIT_USERNAME")
	setStr(&c.Reddit.Password, "RDRREAD_REDDIT_PASSWORD")
	setStr(&c.Reddit.UserAgent, "RDRREAD_REDDIT_USER_AGENT")
	setStr(&c.Reddit.Proxy, "RDRREAD_REDDIT_PROXY")

	setInt(&c.Ingest.GlobalQPM, "RDRREAD_INGEST_GLOBAL_QPM")
}

// 代理若未显式配置，http.Transport 会自动读取 HTTP(S)_PROXY 环境变量。
func setStr(dst *string, key string) {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		*dst = v
	}
}

func setInt(dst *int, key string) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return
	}
	n, err := strconv.Atoi(v)
	if err == nil {
		*dst = n
	}
}

func setBool(dst *bool, key string) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return
	}
	b, err := strconv.ParseBool(v)
	if err == nil {
		*dst = b
	}
}

// SetDataDir 覆盖数据目录，并同步重算依赖它的派生路径。
func (c *Config) SetDataDir(dir string) {
	if dir == "" {
		return
	}
	c.DataDir = dir
	c.Media.Dir = filepath.Join(dir, "media")
}

// DBPath 返回 SQLite 文件路径。
func (c *Config) DBPath() string {
	return filepath.Join(c.DataDir, "rdread.db")
}
