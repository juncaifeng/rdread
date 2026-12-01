package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// TestSQLiteCapabilities 固化设计文档的风险项 A/B：
// 现代 c 版 SQLite 是否带 FTS5，以及 trigram 分词器是否可用（中文检索的前提）。
// 这个测试失败等于存储层的检索方案要改，必须在最早期暴露。
func TestSQLiteCapabilities(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "probe.db"))
	if err != nil {
		t.Fatalf("打开数据库: %v", err)
	}
	defer db.Close()

	rows, err := db.Query("PRAGMA compile_options")
	if err != nil {
		t.Fatalf("读取编译选项: %v", err)
	}
	defer rows.Close()

	var opts []string
	var hasFTS5 bool
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			t.Fatalf("扫描编译选项: %v", err)
		}
		opts = append(opts, o)
		if strings.Contains(o, "FTS5") {
			hasFTS5 = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历编译选项: %v", err)
	}

	t.Logf("编译选项（含 FTS 相关）: %v", filterContains(opts, "FTS"))
	if !hasFTS5 {
		t.Fatalf("SQLite 未启用 FTS5，检索方案需要改为 LIKE 或引入外部索引")
	}

	// trigram 分词器：中文没有空格分隔，unicode61 对中文等于失效。
	if _, err := db.Exec(`CREATE VIRTUAL TABLE probe USING fts5(title, tokenize='trigram')`); err != nil {
		t.Fatalf("创建 trigram 分词表失败，中文检索需改用其他方案: %v", err)
	}

	if _, err := db.Exec(`INSERT INTO probe(title) VALUES ('Go 的并发模型与调度器'), ('async runtime pitfalls')`); err != nil {
		t.Fatalf("写入: %v", err)
	}

	tests := []struct {
		name  string
		query string
		want  int
	}{
		{"中文子串", "并发模型", 1},
		{"中文单词", "调度器", 1},
		{"英文子串", "runtime", 1},
		{"英文完整词", "async", 1},
		{"无命中", "量子纠缠", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var n int
			// trigram 需要至少 3 个字符的查询串
			if err := db.QueryRow(`SELECT count(*) FROM probe WHERE probe MATCH ?`, tt.query).Scan(&n); err != nil {
				t.Fatalf("查询 %q: %v", tt.query, err)
			}
			if n != tt.want {
				t.Errorf("查询 %q 命中 %d 条，期望 %d 条", tt.query, n, tt.want)
			}
		})
	}
}

func filterContains(in []string, sub string) []string {
	var out []string
	for _, s := range in {
		if strings.Contains(s, sub) {
			out = append(out, s)
		}
	}
	return out
}
