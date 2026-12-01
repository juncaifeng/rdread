# rdread

Reddit 订阅与阅读工具：本地优先、单二进制、可选独立部署。

按 subreddit / 用户 / 关键词搜索 / multireddit / 组合订阅 Reddit，增量抓取、本地留存正文与媒体、支持热门评论，并提供 CLI、WebUI 与 MCP 三种入口。

> 当前状态：**M0 — 设计完成，代码为脚手架**。功能尚不可用。

## 文档

- [设计文档](docs/design.md)：架构、数据模型、调度策略、接口契约、里程碑、决策记录

## 目录

```
cmd/rdread          进程入口
internal/version    版本信息（ldflags 注入）
internal/httpapi    REST / SSE / metrics / 静态资源
web/                Svelte + Vite 前端（dist 通过 go:embed 打入二进制）
docs/               设计文档
docker/             lean / full 两套镜像
.github/workflows   CI / Release / Docker
```

## 本地开发

```bash
go run ./cmd/rdread version
go run ./cmd/rdread serve --addr 127.0.0.1:8787   # WebUI: http://127.0.0.1:8787

# 前端（可选，仅改界面时需要）
cd web && npm ci && npm run dev                    # Vite 代理 /api 到 8787
cd web && npm run build                            # 产物写入 web/dist
```

仓库里提交了占位文件 `web/placeholder/index.html`，因此**没有 Node 环境也能 `go build`**。发布构建用 `-tags embeddist` 打入真实前端产物（`web/dist`），CI、Docker、goreleaser 都按此约定执行。

## 测试与静态检查

```bash
go vet ./...
golangci-lint run
go test ./... -race
```

## 分发

| 产物 | 位置 |
|---|---|
| 二进制 | Release 页的 `rdread_<version>_<os>_<arch>.tar.gz` / `.zip`，附 `checksums.txt` |
| 容器（精简，无 ffmpeg） | `ghcr.io/juncaifeng/rdread:latest-lean` |
| 容器（含 ffmpeg，视频可用） | `ghcr.io/juncaifeng/rdread:latest-full` |

## 许可

未声明许可证前，默认保留所有权利。
