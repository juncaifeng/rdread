# rdread 设计文档

Reddit 订阅与阅读工具。本地优先、单二进制、可选独立部署。

- 状态：M0（设计已定，代码未开始）
- 最后更新：2026-12-01

---

## 1. 目标与非目标

### 目标

1. 按 **subreddit / 用户 / 关键词搜索 / multireddit / 组合** 订阅 Reddit，增量抓取、不重不漏。
2. 本地留存正文与媒体，能离线读；热门评论可读。
3. 一份核心能力，三个入口共用：**CLI**、**HTTP/WebUI**、**MCP**。
4. Web 端提供**工具自身与订阅状态的可观测性**，而非只有内容列表。
5. 全局过滤规则，把噪音挡在入库之前。

### 非目标

- 不做发帖、评论、投票等写操作（只读）。
- 不做多用户账号体系。
- 不做主动推送（邮件/IM）。留接口，后置。
- 不抓外链正文（只存 og 元信息），不做全文站外抓取。

---

## 2. 形态与入口

```
                 ┌──────────────┐
   终端 ────────► │  rdread CLI  │──local──┐
                 └──────────────┘          │
                        │ --backend http    ▼
                        │            ┌─────────────┐
   浏览器 ──────────────┼───────────►│  core 服务层 │──► SQLite
                        │            └─────────────┘      media/
   MCP 客户端 ──────────┤                  ▲
   (stdio / http)       │                  │
                        └─ serve ──────────┘
```

关键约束：**CLI 既能连远端后端，也能独立运行**。因此核心能力必须落在一个不依赖 Web 框架的包（`internal/core`）里，CLI / HTTP / MCP 都只是它的薄壳，不允许出现第二套业务实现。

| 入口 | 运行方式 |
|---|---|
| `rdread <cmd>` | `--backend local`（默认）：进程内直调 core；`--backend http://host:port`：REST 客户端 |
| `rdread serve` | 起 HTTP 服务，内含 WebUI + REST + SSE + `/metrics` |
| `rdread mcp serve` | stdio MCP，背后同样调 core；远端模式下由 `serve` 暴露 `/mcp` |

本地模式定位为**手动单次同步**（`rdread sync`）；常驻抓取只由 `serve` 承担，避免多进程抢 SQLite。

---

## 3. 分层

```
cmd/rdread/main.go        进程入口，只做装配
internal/cli              命令树（cobra），参数校验、输出渲染
internal/httpapi          REST 路由、SSE、/metrics、静态资源
internal/mcpserver        工具定义（默认只读）
internal/core             领域模型 + 业务门面 Service（唯一真相源）
internal/store            SQLite 封装、迁移、查询、FTS
internal/reddit           OAuth、HTTP 客户端、限流、listing 分页、评论树、媒体解析
internal/ingest           调度器、游标、两阶段过滤、媒体任务队列
internal/version          版本信息（ldflags 注入）
web/                      Svelte + Vite 源码；dist 通过 go:embed 打入二进制
```

依赖方向单向：`cli/httpapi/mcpserver → core → store/reddit`。`ingest` 被 `core` 使用，不被上层直接引用。

---

## 4. 数据模型

约定：时间一律 Unix 秒（`INTEGER`）；Reddit 的 base36 id 与 fullname 同时保留（fullname 用于分页游标）。SQLite 开启 `WAL` + `busy_timeout=5000` + `foreign_keys=ON`。

### 4.1 source（订阅源）

```sql
CREATE TABLE source (
    id                   INTEGER PRIMARY KEY,
    kind                 TEXT    NOT NULL,   -- subreddit|user_posts|user_comments|search|multireddit|combo
    name                 TEXT    NOT NULL,   -- 展示名，如 "r/golang" / "u/spez" / "搜: rust 异步"
    spec                 TEXT    NOT NULL,   -- JSON，见 4.2
    enabled              INTEGER NOT NULL DEFAULT 1,
    priority             INTEGER NOT NULL DEFAULT 100,   -- 越小越优先
    poll_interval_s      INTEGER NOT NULL DEFAULT 900,
    bootstrap_pages      INTEGER NOT NULL DEFAULT 3,     -- 新订阅回填页数
    next_poll_at         INTEGER NOT NULL DEFAULT 0,
    cursor_newest        TEXT,               -- 最近见到的 fullname，如 t3_abc123
    cursor_newest_created_utc INTEGER,
    last_run_at          INTEGER,
    last_ok_at           INTEGER,
    error_streak         INTEGER NOT NULL DEFAULT 0,
    backoff_until        INTEGER NOT NULL DEFAULT 0,
    created_at           INTEGER NOT NULL
);

CREATE UNIQUE INDEX ux_source_kind_spec ON source(kind, spec);
CREATE INDEX ix_source_due ON source(enabled, next_poll_at);
```

### 4.2 spec 结构

```jsonc
// subreddit
{ "subreddit": "golang", "sort": "new", "include_comments": false }

// user_posts / user_comments
{ "username": "spez", "kind": "posts" }

// search：可限定子版，可限定时间窗
{ "query": "async runtime", "subreddit": "rust", "sort": "new", "timeframe": "week", "restrict_sr": true }

// multireddit：Reddit 自带多订阅
{ "user": "spez", "multiname": "tech" }

// combo：本地组合多个源，共用一套抓取与过滤
{ "members": ["r/golang", "r/rust", "u/spez"] }
```

### 4.3 post 与 post_state（分表）

帖子的 `score` / `num_comments` 会被刷新覆盖，但用户的已读/收藏/备注不能丢，所以状态单独成表。

```sql
CREATE TABLE post (
    id            TEXT PRIMARY KEY,        -- base36，不带 t3_ 前缀
    subreddit     TEXT NOT NULL,
    author        TEXT,
    title         TEXT NOT NULL,
    selftext      TEXT,                    -- Markdown 原文
    url           TEXT,
    permalink     TEXT NOT NULL,
    domain        TEXT,
    flair         TEXT,
    is_self       INTEGER NOT NULL DEFAULT 0,
    over_18       INTEGER NOT NULL DEFAULT 0,
    score         INTEGER NOT NULL DEFAULT 0,
    num_comments  INTEGER NOT NULL DEFAULT 0,
    created_utc   INTEGER NOT NULL,
    fetched_at    INTEGER NOT NULL,
    refreshed_at  INTEGER,
    refresh_count INTEGER NOT NULL DEFAULT 0,
    media_state   TEXT NOT NULL DEFAULT 'none'  -- none|pending|partial|ready|failed
);

CREATE INDEX ix_post_created ON post(created_utc DESC);
CREATE INDEX ix_post_subreddit ON post(subreddit, created_utc DESC);

CREATE TABLE post_state (
    post_id    TEXT PRIMARY KEY REFERENCES post(id) ON DELETE CASCADE,
    read_at    INTEGER,
    starred_at INTEGER,
    hidden_at  INTEGER,
    note       TEXT
);
```

### 4.4 comment

只存前 N 层，`more_count` 记下被折叠的数量，避免一棵大树全量落库。

```sql
CREATE TABLE comment (
    id           TEXT PRIMARY KEY,
    post_id      TEXT NOT NULL REFERENCES post(id) ON DELETE CASCADE,
    parent_id    TEXT,                     -- 顶级为 t3_<post>
    depth        INTEGER NOT NULL,
    author       TEXT,
    body         TEXT NOT NULL,
    score        INTEGER NOT NULL DEFAULT 0,
    created_utc  INTEGER NOT NULL,
    is_submitter INTEGER NOT NULL DEFAULT 0,
    stickied     INTEGER NOT NULL DEFAULT 0,
    more_count   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX ix_comment_post ON comment(post_id, depth, score DESC);
```

### 4.5 media

内容寻址：文件名取 sha256 前两位分桶，天然去重。

```sql
CREATE TABLE media (
    id         INTEGER PRIMARY KEY,
    post_id    TEXT NOT NULL REFERENCES post(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,              -- image|gallery_image|video|poster
    ordinal    INTEGER NOT NULL DEFAULT 0,
    remote_url TEXT NOT NULL,
    local_path TEXT,
    bytes      INTEGER,
    sha256     TEXT,
    status     TEXT NOT NULL DEFAULT 'pending',  -- pending|ready|failed|skipped
    error      TEXT,
    fetched_at INTEGER
);

CREATE UNIQUE INDEX ux_media_post_ord ON media(post_id, kind, ordinal);
CREATE INDEX ix_media_status ON media(status);
```

### 4.6 运行与可观测

```sql
CREATE TABLE fetch_run (
    id                  INTEGER PRIMARY KEY,
    source_id           INTEGER REFERENCES source(id) ON DELETE CASCADE,
    started_at          INTEGER NOT NULL,
    ended_at            INTEGER,
    status              TEXT NOT NULL,     -- running|ok|partial|error|skipped
    http_status         INTEGER,
    pages               INTEGER NOT NULL DEFAULT 0,
    items_seen          INTEGER NOT NULL DEFAULT 0,
    items_new           INTEGER NOT NULL DEFAULT 0,
    items_updated       INTEGER NOT NULL DEFAULT 0,
    items_filtered      INTEGER NOT NULL DEFAULT 0,
    ratelimit_remaining INTEGER,
    ratelimit_reset     INTEGER,
    error               TEXT
);

CREATE INDEX ix_run_started ON fetch_run(started_at DESC);
CREATE INDEX ix_run_source ON fetch_run(source_id, started_at DESC);
```

```sql
CREATE TABLE filter_rule (
    id            INTEGER PRIMARY KEY,
    scope         TEXT NOT NULL DEFAULT 'global',  -- global|<source_id>
    priority      INTEGER NOT NULL DEFAULT 100,
    action        TEXT NOT NULL,                   -- drop|hide|tag|boost
    stage         INTEGER NOT NULL DEFAULT 1,      -- 1=入库前 2=宽限期后
    match         TEXT NOT NULL,                   -- JSON，见 7 节
    grace_s       INTEGER NOT NULL DEFAULT 0,      -- 仅 stage=2 有效
    tag           TEXT,
    enabled       INTEGER NOT NULL DEFAULT 1,
    hit_count     INTEGER NOT NULL DEFAULT 0
);
```

```sql
CREATE TABLE kv (            -- 全局状态：限流快照、统计计数器等
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE credential (    -- Reddit OAuth，见 14 节安全说明
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    client_id     TEXT NOT NULL,
    client_secret TEXT NOT NULL,
    username      TEXT NOT NULL,
    refresh_token TEXT,
    access_token  TEXT,
    expires_at    INTEGER,
    scope         TEXT
);
```

### 4.7 全文检索

```sql
CREATE VIRTUAL TABLE post_fts USING fts5(
    title, selftext,
    content='post', content_rowid='rowid',
    tokenize='trigram'
);
```

`trigram` 同时支持英文子串与中文（中文没有空格，`unicode61` 等于失效）。代价是不做词干化，检索偏"子串匹配"，且查询串少于 3 个字符时 FTS 无法匹配，上层回退到 `LIKE`。

**已验证**（`internal/store/capability_test.go`）：`modernc.org/sqlite v1.64.0` 默认编译开启 `ENABLE_FTS5`，无需 build tag；`trigram` 分词器可用，中文子串与英文子串均能命中。该测试作为回归门禁，防止升级驱动后悄悄退化。

---

## 5. 抓取与调度

### 5.1 限流是全局的

Reddit 配额按 OAuth client 计（非商业用途约 100 QPM），不按源。因此：

- 全进程**单一令牌桶**（`golang.org/x/time/rate`）。
- 每次响应后读 `X-Ratelimit-Remaining` / `X-Ratelimit-Reset` 校准桶的余量与恢复速率。
- 收到 429：睡到 `X-Ratelimit-Reset`，**不要**用指数退避（会白白浪费恢复窗口）。
- 连续 5xx 才走指数退避，并累加 `source.error_streak`，写 `backoff_until`。

### 5.2 调度器无状态

不在内存里维护优先队列，直接以 DB 为准：

```sql
UPDATE source SET next_poll_at = :now + poll_interval_s
WHERE id = (
  SELECT id FROM source
  WHERE enabled = 1 AND backoff_until <= :now AND next_poll_at <= :now
  ORDER BY priority ASC, next_poll_at ASC LIMIT 1
)
RETURNING *;
```

每 `scheduler_tick_s` 拉一次，按 `priority` + 最久未刷。好处：**重启不丢调度状态**，将来多进程也不冲突。

### 5.3 增量游标

- 列表走 `/new`（或 `sort=new`），按 `after` 分页。
- 撞见已知 `id` 即停，把本页最后一个 fullname 写回 `cursor_newest`。
- 新订阅用 `bootstrap_pages` 回填，回填完成后才转入增量。
- **置顶帖防误判**：连续 N 条都命中已知（默认 N=3）才停，避免首条是置顶旧帖导致本页整批丢弃。

### 5.4 分数是时效量

入库后 `score_refresh_window_h`（默认 24h）内，按递增间隔刷新 `score` / `num_comments`，最多 `score_refresh_max` 次（默认 5），之后冻结。否则一条老帖会被无限刷新，纯烧额度。

### 5.5 评论二级抓取

列表阶段只拿 `num_comments`，不拉评论树。仅在以下任一条件成立时抓：

1. 用户在 UI/CLI 里打开该帖（按需）；
2. 命中"评论值得看"规则：`num_comments >= X` 且 `age < Y`。

这是省额度最有效的一刀，必须在 M1 就定下来，否则架构会围绕"全量抓评论"长歪。

---

## 6. 媒体本地化

按需下载（`mode = on_demand`）：打开帖子或被标为稍后读时才入队，避免几十 G 的被动膨胀。

| 类型 | 解析 | 处理 |
|---|---|---|
| 单图 | `url` 以 `i.redd.it` 结尾 | 直下，sha256 内容寻址 |
| gallery | `media_metadata[id]` | 展开多图，`ordinal` 递增 |
| 视频 | `secure_media.reddit_video.dash_url` / `fallback_url` | 需 ffmpeg 合流音视频 |
| 缩略图 | `preview.images[0]` | 存 `poster`，用作视频占位与列表缩略图 |
| 外链 | 其它 | 只存 og:title / og:image，不抓正文 |

要点：

- **优先原图 URL**。`preview.redd.it` 带签名参数会过期，不能作为长期地址。
- **ffmpeg 缺失必须降级**，不能阻塞入库：只存 `poster` + 原始链接，`media.status = 'skipped'`，UI 显示"视频需原站播放"。
- 同一 URL 并发下载用 `singleflight` 合并；总并发受令牌桶约束。
- 缓存清理按 LRU + `max_bytes` 阈值，清理只删文件不改 `media` 行（改 `status='skipped'`）。

---

## 7. 两阶段过滤

帖子刚出现时 `score` / `num_comments` 不可用，所以规则必须分两段执行：

| 阶段 | 时机 | 可用字段 | 动作 |
|---|---|---|---|
| stage 1 | 入库前 | author / flair / domain / title / over_18 / subreddit | `drop` 直接丢弃，省额度省存储 |
| stage 2 | 宽限期（`grace_s`，默认 6h）后 | + score / num_comments | `hide` 标记隐藏，**不物理删除** |

`match` 的 JSON 结构：

```json
{
  "author_allow": ["^spez$"],
  "author_deny": [".*bot$"],
  "flair_deny": ["^Meme$"],
  "domain_deny": ["youtube.com", "tiktok.com"],
  "title_deny": ["(?i)\\b(hiring|promo)\\b"],
  "title_allow": [],
  "nsfw": false,
  "min_score": 50,
  "min_comments": 10,
  "lang": ["en"]
}
```

规则按 `priority` 顺序求值，先命中先执行。`drop` 一旦命中立即终止后续规则。

必须提供 **dry-run**：`rdread source test <spec>` 和 Web 里的"规则试运行"要能回答"这周会命中多少条、被丢掉的有哪些"，否则用户不敢调阈值。

---

## 8. 接口契约

### 8.1 REST

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/sources` | 列表，含健康字段 |
| POST | `/api/sources` | 新增（body 含 kind + spec） |
| PATCH | `/api/sources/{id}` | 改 interval / priority / enabled / rules |
| DELETE | `/api/sources/{id}` | 删除 |
| POST | `/api/sources/{id}/poll` | 手动触发一次 |
| POST | `/api/sources/test` | dry-run，不入库 |
| GET | `/api/posts` | `?source=&unread=&starred=&q=&sort=new\|score&since=&limit=&cursor=` |
| GET | `/api/posts/{id}` | 详情；`?comments=1` 时附评论树（缓存优先） |
| POST | `/api/posts/{id}/state` | `{read,starred,hidden,note}` 局部更新 |
| POST | `/api/posts/{id}/media` | 触发按需下载 |
| GET | `/api/stats` | 汇总：源健康、额度、队列、缓存 |
| GET | `/api/events` | SSE：抓取开始/结束、错误、额度变化 |
| GET | `/metrics` | Prometheus 文本格式 |
| GET | `/health` | 存活探针 |

分页统一用 `cursor`（opaque base64，内部是 `(created_utc, id)`），不用 offset，避免翻页漂移。

### 8.2 MCP 工具

与 REST 共用 `core.Service`，同一份定义支持 stdio 与 Streamable HTTP。

| 工具 | 读/写 | 说明 |
|---|---|---|
| `rd_list_sources` | 读 | 源列表 + 健康 |
| `rd_search_posts` | 读 | 关键词/子版/未读筛选 |
| `rd_get_post` | 读 | 单帖，可选评论 |
| `rd_get_stats` | 读 | 可观测汇总 |
| `rd_list_errors` | 读 | 近期失败聚合 |
| `rd_mark_read` | 写 | 标已读/收藏 |
| `rd_add_source` | 写 | 新增订阅 |
| `rd_poll_source` | 写 | 触发抓取 |

**默认只读**：写工具需 `serve --mcp-allow-write` 才注册。理由很实在——agent 一旦循环调用 `rd_poll_source`，当天配额就没了。

---

## 9. 可观测性

Web 首页即仪表盘，数据全部来自 `fetch_run` / `source` / `media` 表，不解析日志。

1. **源健康卡片**：上次成功、连续失败数、退避剩余、24h 新增曲线。
2. **额度仪表**：remaining / reset，与 `fetch_run` 记录互相印证。
3. **抓取流水**：最近 N 次 run 的状态、页数、新增/更新/过滤、耗时。
4. **媒体缓存**：总量、命中率、清理入口。
5. **错误尾部**：按源聚合，不铺日志瀑布。

`/metrics` 暴露同名指标，便于接 Prometheus/Grafana。

---

## 10. 配置

`config.toml`，环境变量可逐项覆盖（`RDRREAD_` 前缀）。

```toml
data_dir = "data"

[server]
addr = "127.0.0.1:8787"
insecure_bind = false        # 非回环地址必须显式置 true

[reddit]
client_id = ""
client_secret = ""
username = ""
password = ""
user_agent = "windows:rdread:0.1.0 (by /u/CHANGEME)"
proxy = ""                   # 留空走环境变量 HTTP(S)_PROXY
timeout_s = 30

[ingest]
global_qpm = 90              # 低于 100，留余量
scheduler_tick_s = 5
default_poll_interval_s = 900
bootstrap_pages = 3
known_streak_stop = 3        # 连续命中已知帖多少条即停止翻页
score_refresh_window_h = 24
score_refresh_max = 5
max_comment_depth = 3
list_page_size = 100

[media]
mode = "on_demand"           # off|on_demand|eager
dir = "data/media"
max_bytes = 21474836480
ffmpeg = ""                  # 留空则查 PATH
```

环境变量前缀 `RDRREAD_`，凭证类推荐走环境变量而不是文件。

无鉴权的安全边界：

- 默认只 bind `127.0.0.1`；
- 绑非回环必须显式 `insecure_bind = true`，启动时打印醒目警告；
- 预留 `--token` 可选鉴权，不做多用户。

---

## 11. 分发

| 产物 | 方式 |
|---|---|
| 二进制 | goreleaser：linux/darwin/windows × amd64/arm64，tar.gz / zip + `checksums.txt` + SBOM + provenance attestation |
| 容器（稳定通道） | `ghcr.io/juncaifeng/rdread:latest-lean`（distroless，无 ffmpeg）<br>`ghcr.io/juncaifeng/rdread:latest-full`（debian-slim + ffmpeg） |
| 容器（开发通道） | `:dev` / `:dev-lean` / `:dev-full`，随 `dev` 分支每次提交更新 |
| 容器（版本化） | `:<version>-lean` / `:<version>-full`，仅 tag 触发 |

分支模型：`dev` 日常开发 → `main` 只接收合并 → 在 `main` 上打 `v*` tag 触发 release。
`v*-rc.*` 自动标记为 prerelease。

`CGO_ENABLED=0` 全平台交叉编译——这是选 `modernc.org/sqlite` 换来的红利，goreleaser 配置因此极简。

前端产物由 CI 构建后，在 `-tags embeddist` 下经 `go:embed` 打入二进制；默认构建（无 tag）内嵌 `web/placeholder` 占位页，保证**没有 Node 环境也能 `go build` / `go test`**。代价是忘记加 tag 会静默打出占位页，因此 CI 的 build job 一律带 tag 编译，把约定固化成门禁。

---

## 12. 里程碑

| 阶段 | 内容 | 验收 | 状态 |
|---|---|---|---|
| M1 | store + 迁移；OAuth + 令牌桶；subreddit `/new` 增量；CLI `source add/sync/ls/read`；`doctor`；极简列表页 | 订阅 5 个 sub 连续跑 3 天，无重复、无遗漏 | **已完成**（长跑观察中） |
| M2 | 五种订阅类型；两阶段过滤 + dry-run；`source test` | 噪音条目下降 ≥ 50%，规则可解释 | 待开始 |
| M3 | 媒体按需下载（图/gallery/video 降级）；评论树；FTS | 断网可读完整帖 | 待开始 |
| M4 | REST + SSE + `/metrics`；MCP（只读）；双镜像；`--backend http` | 远端 CLI 与 MCP 可用，仪表盘数据自洽 | 部分完成（REST 已通） |
| M5 | 调度优化、缓存 LRU、配置导入导出、`-race` 压测 | 长跑 30 天无泄漏 | 待开始 |

---

## 13. 决策记录

| # | 决策 | 理由 / 代价 |
|---|---|---|
| D1 | Go 单二进制 | 部署最省心；WebUI/MCP 生态比 Python 贵一点，可接受 |
| D2 | 自写 `net/http` 客户端 | 完全掌控限流头、并发、重试；代价是 OAuth 与分页要自己写 |
| D3 | `modernc.org/sqlite`（纯 Go） | 免 CGO、免 mingw、可交叉编译；代价是性能略逊原生 |
| D4 | DB 驱动调度 | 重启不丢状态，为将来多进程留路 |
| D5 | 两阶段过滤 | 帖子初期无 score，单阶段必然误杀 |
| D6 | 评论二级抓取 | 省额度的最大来源 |
| D7 | 媒体按需 + 内容寻址 | 磁盘可控、天然去重 |
| D8 | 无鉴权、仅回环/内网 | 个人工具；用 `insecure_bind` 显式开关兜住误暴露 |
| D9 | MCP 默认只读 | 防止 agent 循环抓取烧穿配额 |
| D10 | 镜像只推 ghcr.io | `GITHUB_TOKEN` 即可，零长期密钥 |
| D11 | 双镜像 lean/full | 默认轻量；视频能力按需选择 |
| D12 | 前端 Svelte + Vite | 阅读交互优于模板方案；代价是 CI 多一套 node 构建 |

---

## 14. 风险与待验证

| # | 事项 | 影响 | 验证时机 |
|---|---|---|---|
| A | ~~`modernc.org/sqlite` 的 FTS5 build tag 是否生效~~ | 搜索功能 | **已解决**：v1.64.0 默认开启 `ENABLE_FTS5`，无需 tag，已固化为测试 |
| B | ~~`trigram` 分词器可用性~~ | 中文检索 | **已解决**：可用，中文/英文子串均命中，已固化为测试 |
| C | Reddit 网络可达性（需代理） | 全功能 | M1 `doctor` |
| D | `v.redd.it` DASH 合流，ffmpeg 缺失时的降级体验 | 视频 | M3 |
| E | `preview.redd.it` 签名 URL 过期 | 缩略图 | M3 |
| F | Reddit API 条款与配额调整 | 全功能 | 持续观察 |
| G | `credential` 表明文存 refresh token | 安全 | M1 落盘权限 0600；后续接 OS keyring |
| H | Windows 下媒体文件句柄占用（清理时删不掉） | 缓存清理 | M5 |
