package web

import "io/fs"

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		// 目录由 go:embed 保证存在，走到这里说明构建产物被破坏。
		panic(err)
	}
	return sub
}
