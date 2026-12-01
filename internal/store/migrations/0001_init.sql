-- M1 初始 schema。
--
-- 约定：
--   * 时间一律 Unix 秒（INTEGER）
--   * 帖子 id 用 base36（不带 t3_ 前缀），fullname 另存于 cursor_* 与 name 字段
--   * 帖子的易变字段（score/num_comments）会刷新，用户状态放 post_state 分表

CREATE TABLE source (
    id                       INTEGER PRIMARY KEY,
    kind                     TEXT    NOT NULL,
    name                     TEXT    NOT NULL,
    spec                     TEXT    NOT NULL,
    enabled                  INTEGER NOT NULL DEFAULT 1,
    priority                 INTEGER NOT NULL DEFAULT 100,
    poll_interval_s          INTEGER NOT NULL DEFAULT 900,
    bootstrap_pages          INTEGER NOT NULL DEFAULT 3,
    next_poll_at             INTEGER NOT NULL DEFAULT 0,
    cursor_newest            TEXT    NOT NULL DEFAULT '',
    cursor_newest_created_utc INTEGER NOT NULL DEFAULT 0,
    last_run_at              INTEGER,
    last_ok_at               INTEGER,
    error_streak             INTEGER NOT NULL DEFAULT 0,
    backoff_until            INTEGER NOT NULL DEFAULT 0,
    created_at               INTEGER NOT NULL
);

CREATE UNIQUE INDEX ux_source_kind_spec ON source(kind, spec);
CREATE INDEX ix_source_due ON source(enabled, next_poll_at);

CREATE TABLE post (
    id            TEXT PRIMARY KEY,
    subreddit     TEXT NOT NULL,
    author        TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL,
    selftext      TEXT NOT NULL DEFAULT '',
    url           TEXT NOT NULL DEFAULT '',
    permalink     TEXT NOT NULL,
    domain        TEXT NOT NULL DEFAULT '',
    flair         TEXT NOT NULL DEFAULT '',
    is_self       INTEGER NOT NULL DEFAULT 0,
    over_18       INTEGER NOT NULL DEFAULT 0,
    stickied      INTEGER NOT NULL DEFAULT 0,
    score         INTEGER NOT NULL DEFAULT 0,
    num_comments  INTEGER NOT NULL DEFAULT 0,
    created_utc   INTEGER NOT NULL,
    fetched_at    INTEGER NOT NULL,
    refreshed_at  INTEGER,
    refresh_count INTEGER NOT NULL DEFAULT 0,
    media_state   TEXT NOT NULL DEFAULT 'none'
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

CREATE TABLE comment (
    id           TEXT PRIMARY KEY,
    post_id      TEXT NOT NULL REFERENCES post(id) ON DELETE CASCADE,
    parent_id    TEXT NOT NULL DEFAULT '',
    depth        INTEGER NOT NULL,
    author       TEXT NOT NULL DEFAULT '',
    body         TEXT NOT NULL,
    score        INTEGER NOT NULL DEFAULT 0,
    created_utc  INTEGER NOT NULL,
    is_submitter INTEGER NOT NULL DEFAULT 0,
    stickied     INTEGER NOT NULL DEFAULT 0,
    more_count   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX ix_comment_post ON comment(post_id, depth, score DESC);

CREATE TABLE media (
    id         INTEGER PRIMARY KEY,
    post_id    TEXT NOT NULL REFERENCES post(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    ordinal    INTEGER NOT NULL DEFAULT 0,
    remote_url TEXT NOT NULL,
    local_path TEXT,
    bytes      INTEGER,
    sha256     TEXT,
    status     TEXT NOT NULL DEFAULT 'pending',
    error      TEXT,
    fetched_at INTEGER
);

CREATE UNIQUE INDEX ux_media_post_ord ON media(post_id, kind, ordinal);
CREATE INDEX ix_media_status ON media(status);

CREATE TABLE fetch_run (
    id                  INTEGER PRIMARY KEY,
    source_id           INTEGER REFERENCES source(id) ON DELETE CASCADE,
    started_at          INTEGER NOT NULL,
    ended_at            INTEGER,
    status              TEXT NOT NULL,
    http_status         INTEGER NOT NULL DEFAULT 0,
    pages               INTEGER NOT NULL DEFAULT 0,
    items_seen          INTEGER NOT NULL DEFAULT 0,
    items_new           INTEGER NOT NULL DEFAULT 0,
    items_updated       INTEGER NOT NULL DEFAULT 0,
    items_filtered      INTEGER NOT NULL DEFAULT 0,
    ratelimit_remaining INTEGER NOT NULL DEFAULT -1,
    ratelimit_reset     INTEGER NOT NULL DEFAULT 0,
    error               TEXT
);

CREATE INDEX ix_run_started ON fetch_run(started_at DESC);
CREATE INDEX ix_run_source ON fetch_run(source_id, started_at DESC);

CREATE TABLE filter_rule (
    id         INTEGER PRIMARY KEY,
    scope      TEXT NOT NULL DEFAULT 'global',
    priority   INTEGER NOT NULL DEFAULT 100,
    action     TEXT NOT NULL,
    stage      INTEGER NOT NULL DEFAULT 1,
    match      TEXT NOT NULL,
    grace_s    INTEGER NOT NULL DEFAULT 0,
    tag        TEXT,
    enabled    INTEGER NOT NULL DEFAULT 1,
    hit_count  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE kv (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE credential (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    client_id     TEXT NOT NULL,
    client_secret TEXT NOT NULL,
    username      TEXT NOT NULL,
    refresh_token TEXT NOT NULL DEFAULT '',
    access_token  TEXT NOT NULL DEFAULT '',
    expires_at    INTEGER NOT NULL DEFAULT 0,
    scope         TEXT NOT NULL DEFAULT ''
);

-- 全文检索：trigram 分词器同时支持英文子串与中文（无空格切分）。
-- 不满足 3 字符的查询由上层回退到 LIKE。
CREATE VIRTUAL TABLE post_fts USING fts5(
    title,
    selftext,
    content='post',
    content_rowid='rowid',
    tokenize='trigram'
);

CREATE TRIGGER post_ai AFTER INSERT ON post BEGIN
    INSERT INTO post_fts(rowid, title, selftext) VALUES (new.rowid, new.title, new.selftext);
END;

CREATE TRIGGER post_ad AFTER DELETE ON post BEGIN
    INSERT INTO post_fts(post_fts, rowid, title, selftext) VALUES ('delete', old.rowid, old.title, old.selftext);
END;

CREATE TRIGGER post_au AFTER UPDATE ON post BEGIN
    INSERT INTO post_fts(post_fts, rowid, title, selftext) VALUES ('delete', old.rowid, old.title, old.selftext);
    INSERT INTO post_fts(rowid, title, selftext) VALUES (new.rowid, new.title, new.selftext);
END;
