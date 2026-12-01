# rdread

Reddit 订阅与阅读工具：本地优先、单二进制、可选独立部署。

按 subreddit / 用户 / 关键词搜索 / multireddit / 组合订阅 Reddit，增量抓取、本地留存正文与媒体、支持热门评论，并提供 CLI、WebUI 与 MCP 三种入口。

> 当前状态：**M1 完成**。subreddit 增量抓取、CLI 阅读、全文检索、WebUI 列表与阅读、`doctor` 体检可用。
> 用户 / 搜索 / multireddit 订阅（M2）、媒体本地化与评论（M3）、MCP（M4）尚未实现。

## 文档

- [设计文档](docs/design.md)：架构、数据模型、调度策略、接口契约、里程碑、决策记录

## 快速开始

```bash
# 1. 体检：网络、代理、数据库、凭证一次问清楚
rdread doctor

# 2. 配置凭证（推荐环境变量，避免明文落盘）
export RDRREAD_REDDIT_CLIENT_ID=...
export RDRREAD_REDDIT_CLIENT_SECRET=...
export RDRREAD_REDDIT_USERNAME=...
export RDRREAD_REDDIT_PASSWORD=...
#    Reddit 走代理时再设置
export HTTPS_PROXY=http://127.0.0.1:7897

# 3. 订阅并抓取
rdread source add r/golang
rdread sync
rdread ls --unread
rdread read <id>

# 4. 起 WebUI 与常驻抓取
rdread serve            # http://127.0.0.1:8787
```

凭证也可以在 `config.toml` 里配置，参考 [config.toml.example](config.toml.example)。

## 命令

| 命令 | 说明 |
|---|---|
| `rdread doctor` | 体检配置、数据库、代理连通性、Reddit 授权与额度 |
| `rdread source add <r/name>` | 订阅（支持 `r/a+b` 组合路径） |
| `rdread source ls\|rm\|enable\|disable` | 管理订阅源 |
| `rdread sync [id]` | 立即抓取一次 |
| `rdread ls [-u] [-s sub] [-n 20] [--json]` | 列出帖子 |
| `rdread read <id>` | 读帖，读完自动标已读 |
| `rdread search <query>` | 全文检索（中文/英文子串均可） |
| `rdread serve [--no-schedule]` | WebUI + REST + 常驻抓取 |

全局参数：`--config <path>`、`--data-dir <dir>`。

## 设计要点

- **调度无状态**：到期订阅源用 `UPDATE ... RETURNING` 原子领取，重启不丢进度，将来多进程也不冲突。
- **增量水位线**：游标存"最近见到的 `created_utc` + fullname"，连续命中已知帖达阈值即停止翻页，避免置顶旧帖造成整页误判。
- **限流是全局的**：按 OAuth client 计配额，单令牌桶 + 读取 `X-Ratelimit-*` 动态校正，429 时按 reset 头等待。
- **不加 build tag 也能编译**：默认内嵌占位页，发布构建用 `-tags embeddist` 打入真实前端。

## 目录

```
cmd/rdread          进程入口
internal/cli        命令树
internal/core       业务门面（CLI / HTTP / MCP 共用）
internal/store      SQLite、迁移、FTS5
internal/reddit     OAuth、限流、listing 分页
internal/ingest     增量抓取与调度
internal/httpapi    REST + 内嵌 WebUI
web/                Svelte + Vite 前端
docs/               设计文档
docker/             lean / full 两套镜像
```

## 本地开发

需要 **Go 1.26+**（依赖集要求）、Node 22+（仅前端）。

```bash
go run ./cmd/rdread doctor --data-dir ./tmp-data
go test ./... -race

# 前端
cd web && npm ci && npm run dev      # Vite 代理 /api 到 8787
cd web && npm run build              # 产物写入 web/dist
```

## 分支与发布

```
dev ──► main ──► tag v0.1.0
│       │         │
│       │         └─ goreleaser 出二进制 + 版本化镜像 + provenance 签名
│       └─ 稳定分支：镜像 latest / latest-lean / latest-full
└─ 日常开发：镜像 dev / dev-lean / dev-full
```

| 分支 / 事件 | CI | 容器镜像 tag |
|---|---|---|
| `dev` | lint / test / build 全量 | `dev`、`dev-lean`、`dev-full`、`sha-<sha>-<flavor>` |
| `main` | 同上 | `latest`、`latest-lean`、`latest-full`、`sha-<sha>-<flavor>` |
| tag `v*` | 同上 + release | `<version>`、`<version>-lean`、`<version>-full` |

发版流程：

```bash
git checkout dev && git merge --ff-only origin/dev   # 同步
# ……在 dev 上开发，CI 按 dev 通道出镜像……
git checkout main && git merge --no-ff dev
git push origin main
git tag v0.1.0 && git push origin v0.1.0             # 触发 release
```

`v*-rc.*`、`v*-beta.*` 这类 tag 会被 goreleaser 自动标记为 prerelease，适合在 `dev` 上做预发。

## 分发

| 产物 | 位置 |
|---|---|
| 二进制 | Release 页的 `rdread_<version>_<os>_<arch>.tar.gz` / `.zip`，附 `checksums.txt` 与 `.sbom.json` |
| 容器 · 稳定（精简，无 ffmpeg） | `ghcr.io/juncaifeng/rdread:latest`（等价于 `latest-lean`） |
| 容器 · 稳定（含 ffmpeg） | `ghcr.io/juncaifeng/rdread:latest-full` |
| 容器 · 开发通道 | `ghcr.io/juncaifeng/rdread:dev` / `:dev-lean` / `:dev-full` |
| 容器 · 指定版本 | `ghcr.io/juncaifeng/rdread:<version>-lean` / `:<version>-full` |

`latest` 只指向精简版，不会被 full 镜像覆盖。

## 许可

未声明许可证前，默认保留所有权利。
