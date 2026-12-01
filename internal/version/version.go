// Package version 保存构建期注入的版本信息。
//
// 版本、提交号、构建时间由 ldflags 在构建时覆盖，例如：
//
//	go build -ldflags "-X github.com/juncaifeng/rdread/internal/version.Version=0.1.0"
package version

import (
	"fmt"
	"runtime"
)

// 构建期注入，未注入时为默认值。
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// String 返回形如 "dev (none, unknown, windows/amd64)" 的单行描述。
func String() string {
	return fmt.Sprintf("%s (%s, %s, %s/%s)", Version, Commit, Date, runtime.GOOS, runtime.GOARCH)
}
