//go:build !embeddist

// Package web 内嵌前端静态资源。
//
// 默认构建内嵌 web/placeholder：不含真实前端，只保证 `go build` / `go test`
// 在没有任何前端产物的全新克隆上也能通过。
//
// 发布构建需打入真实前端产物，使用 `-tags embeddist`，且要求 web/dist 已由
// `npm run build` 生成。CI、Docker、goreleaser 均按此约定执行。
package web

import (
	"embed"
	"io/fs"
)

//go:embed placeholder
var assets embed.FS

// FS 返回内嵌的静态资源根目录。
func FS() fs.FS { return mustSub(assets, "placeholder") }
