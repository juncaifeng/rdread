// Package store 封装 SQLite 存储：连接管理、迁移与各实体查询。
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store 是数据库句柄。
//
// 出于简化考虑，连接池限制为单连接：SQLite 写入本身串行，单连接可以彻底
// 避免 SQLITE_BUSY 与 modernc 驱动下的并发写问题。查询都在毫秒级，
// 对个人工具足够；若将来成为瓶颈，M5 再放开并改用 WAL 多读。
type Store struct {
	db   *sql.DB
	path string
}

// Open 打开（必要时创建）数据库并应用连接级 PRAGMA。
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录 %s: %w", dir, err)
		}
	}

	// PRAGMA 必须写进 DSN，否则只对池中的某一个连接生效。
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)",
		filepath.ToSlash(path),
	)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库 %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接数据库 %s: %w", path, err)
	}

	return &Store{db: db, path: path}, nil
}

// Close 关闭数据库。
func (s *Store) Close() error { return s.db.Close() }

// Path 返回数据库文件路径。
func (s *Store) Path() string { return s.path }

// DB 暴露底层句柄，仅供同包的 migration 与测试使用。
func (s *Store) DB() *sql.DB { return s.db }

// Migration 描述一条已应用的迁移。
type Migration struct {
	Version   int
	Name      string
	AppliedAt time.Time
}

// Migrate 按版本号顺序应用尚未执行的迁移，返回当前版本。
func (s *Store) Migrate(ctx context.Context) (int, error) {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at INTEGER NOT NULL
		)`); err != nil {
		return 0, fmt.Errorf("创建迁移表: %w", err)
	}

	applied, err := s.appliedMigrations(ctx)
	if err != nil {
		return 0, err
	}

	entries, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return 0, fmt.Errorf("枚举迁移文件: %w", err)
	}
	sort.Strings(entries)

	current := 0
	for _, entry := range entries {
		version, err := parseMigrationVersion(entry)
		if err != nil {
			return current, err
		}
		if applied[version] {
			if version > current {
				current = version
			}
			continue
		}

		body, err := migrationFS.ReadFile(entry)
		if err != nil {
			return current, fmt.Errorf("读取迁移 %s: %w", entry, err)
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return current, fmt.Errorf("开启迁移事务: %w", err)
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return current, fmt.Errorf("执行迁移 %s: %w", entry, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)`,
			version, filepath.Base(entry), time.Now().Unix(),
		); err != nil {
			_ = tx.Rollback()
			return current, fmt.Errorf("记录迁移 %s: %w", entry, err)
		}
		if err := tx.Commit(); err != nil {
			return current, fmt.Errorf("提交迁移 %s: %w", entry, err)
		}

		current = version
	}

	return current, nil
}

// SchemaVersion 返回已应用的最大迁移版本，0 表示库尚未初始化。
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var version int
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return 0, nil
		}
		return 0, err
	}
	return version, nil
}

func (s *Store) appliedMigrations(ctx context.Context) (map[int]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("读取已应用迁移: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]bool)
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("扫描迁移版本: %w", err)
		}
		applied[v] = true
	}
	return applied, rows.Err()
}

func parseMigrationVersion(name string) (int, error) {
	base := filepath.Base(name)
	idx := strings.IndexByte(base, '_')
	if idx <= 0 {
		return 0, fmt.Errorf("迁移文件名缺少版本前缀: %s", name)
	}
	v, err := strconv.Atoi(base[:idx])
	if err != nil {
		return 0, fmt.Errorf("迁移文件名版本号非法 %s: %w", name, err)
	}
	return v, nil
}

// Capabilities 汇总存储层的关键能力，供 doctor 使用。
type Capabilities struct {
	FTS5        bool
	TrigramFTS  bool
	JournalMode string
	Version     int
}

// Inspect 探测当前数据库能力（FTS5、trigram 分词器、日志模式）。
func (s *Store) Inspect(ctx context.Context) (Capabilities, error) {
	var caps Capabilities

	rows, err := s.db.QueryContext(ctx, `PRAGMA compile_options`)
	if err != nil {
		return caps, fmt.Errorf("读取编译选项: %w", err)
	}
	for rows.Next() {
		var opt string
		if err := rows.Scan(&opt); err != nil {
			_ = rows.Close()
			return caps, err
		}
		if strings.Contains(opt, "ENABLE_FTS5") {
			caps.FTS5 = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return caps, err
	}

	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&caps.JournalMode); err != nil {
		return caps, fmt.Errorf("读取 journal_mode: %w", err)
	}

	if caps.FTS5 {
		// 在 TEMP 里建表，不污染正式 schema。
		if _, err := s.db.ExecContext(ctx,
			`CREATE VIRTUAL TABLE IF NOT EXISTS temp.trigram_probe USING fts5(x, tokenize='trigram')`); err == nil {
			caps.TrigramFTS = true
			_, _ = s.db.ExecContext(ctx, `DROP TABLE IF EXISTS temp.trigram_probe`)
		}
	}

	version, err := s.SchemaVersion(ctx)
	if err != nil {
		return caps, err
	}
	caps.Version = version

	return caps, nil
}
