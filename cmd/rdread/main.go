// Command rdread 是 Reddit 订阅与阅读工具的进程入口。
//
// 命令树、业务与存储分别在 internal/cli、internal/core、internal/store，
// 设计见 docs/design.md。
package main

import (
	"os"

	"github.com/juncaifeng/rdread/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:]))
}
