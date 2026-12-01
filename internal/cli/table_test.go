package cli

import (
	"strings"
	"testing"
)

func TestDisplayWidth(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"abc", 3},
		{"中文", 4},
		{"a中b", 4},
		{"123s", 4},
		{"", 0},
	}
	for _, tt := range tests {
		if got := displayWidth(tt.in); got != tt.want {
			t.Errorf("displayWidth(%q) = %d，期望 %d", tt.in, got, tt.want)
		}
	}
}

func TestTableAlignsChineseColumns(t *testing.T) {
	tbl := newTable("ID", "名称")
	tbl.add("1", "r/golang")
	tbl.add("2", "r/rust")

	var b strings.Builder
	if err := tbl.render(&b); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("渲染出 %d 行，期望 3 行", len(lines))
	}
	// 表头与数据行的第一列起点必须一致，否则终端里会错位。
	if !strings.HasPrefix(lines[1], "1  ") || !strings.HasPrefix(lines[0], "ID  ") {
		t.Errorf("首列未对齐:\n%s", b.String())
	}
}
