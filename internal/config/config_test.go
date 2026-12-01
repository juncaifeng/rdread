package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefault(t *testing.T) {
	c := Default()
	if c.Server.Addr != "127.0.0.1:8787" {
		t.Errorf("默认监听地址 = %q", c.Server.Addr)
	}
	if c.Ingest.GlobalQPM != 90 {
		t.Errorf("默认 QPM = %d，应低于 Reddit 的 100 留余量", c.Ingest.GlobalQPM)
	}
	if c.Media.Mode != "on_demand" {
		t.Errorf("默认媒体模式 = %q", c.Media.Mode)
	}
}

func TestLoadMissingFileUsesDefaults(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatalf("文件不存在不应报错: %v", err)
	}
	if c.DataDir != "data" {
		t.Errorf("DataDir = %q", c.DataDir)
	}
}

func TestLoadOverridesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `
data_dir = "./var"

[server]
addr = "127.0.0.1:9000"

[reddit]
client_id = "id"
username = "someone"

[ingest]
global_qpm = 42
bootstrap_pages = 5
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := Load(path)
	if err != nil {
		t.Fatalf("加载配置: %v", err)
	}
	if c.Server.Addr != "127.0.0.1:9000" {
		t.Errorf("addr = %q", c.Server.Addr)
	}
	if c.Ingest.GlobalQPM != 42 {
		t.Errorf("global_qpm = %d", c.Ingest.GlobalQPM)
	}
	// 未在文件里出现的字段应保留默认值。
	if c.Ingest.DefaultPollIntervalS != 900 {
		t.Errorf("default_poll_interval_s = %d", c.Ingest.DefaultPollIntervalS)
	}
	if c.Media.Dir != filepath.Join("./var", "media") {
		t.Errorf("media.dir 未按 data_dir 推导: %q", c.Media.Dir)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[reddit]\nclint_id = \"typo\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("拼错字段名应当报错，而不是静默忽略")
	}
}

func TestEnvOverride(t *testing.T) {
	t.Setenv("RDRREAD_REDDIT_CLIENT_ID", "from-env")
	t.Setenv("RDRREAD_INGEST_GLOBAL_QPM", "12")

	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Reddit.ClientID != "from-env" {
		t.Errorf("client_id = %q，环境变量未生效", c.Reddit.ClientID)
	}
	if c.Ingest.GlobalQPM != 12 {
		t.Errorf("global_qpm = %d，环境变量未生效", c.Ingest.GlobalQPM)
	}
}

func TestSetDataDirRedrivesMediaDir(t *testing.T) {
	c := Default()
	c.SetDataDir("/tmp/rd")
	if c.DBPath() != filepath.Join("/tmp/rd", "rdread.db") {
		t.Errorf("DBPath = %q", c.DBPath())
	}
	if c.Media.Dir != filepath.Join("/tmp/rd", "media") {
		t.Errorf("Media.Dir = %q，未跟随 data_dir 重算", c.Media.Dir)
	}
}
