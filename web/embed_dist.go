//go:build embeddist

// 打完真实前端产物的构建变体，见 embed.go 说明。
// 使用方式：先 `cd web && npm run build`，再 `go build -tags embeddist`。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var assets embed.FS

// FS 返回内嵌的静态资源根目录。
func FS() fs.FS { return mustSub(assets, "dist") }
