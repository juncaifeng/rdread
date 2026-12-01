<script>
  let health = $state(null)
  let stats = $state(null)
  let sources = $state([])
  let posts = $state([])
  let selected = $state(null)
  let unreadOnly = $state(false)
  let loading = $state(false)
  let error = $state('')

  async function getJSON(url, init) {
    const res = await fetch(url, init)
    if (!res.ok) throw new Error(`${res.status} ${res.statusText}`)
    return res.json()
  }

  async function refreshMeta() {
    try {
      const [s, src] = await Promise.all([getJSON('/api/stats'), getJSON('/api/sources')])
      stats = s
      sources = src
      health = await getJSON('/health')
    } catch (e) {
      error = e.message
    }
  }

  async function refreshPosts() {
    loading = true
    try {
      const data = await getJSON('/api/posts?limit=30' + (unreadOnly ? '&unread=1' : ''))
      posts = data.posts
      error = ''
    } catch (e) {
      error = e.message
    } finally {
      loading = false
    }
  }

  async function openPost(id) {
    try {
      selected = await getJSON(`/api/posts/${id}`)
      if (!selected.read) {
        await getJSON(`/api/posts/${id}/read`, {
          method: 'POST',
          headers: { 'content-type': 'application/json' },
          body: '{"read":true}'
        })
        const hit = posts.find((p) => p.id === id)
        if (hit) hit.read = true
        refreshMeta()
      }
    } catch (e) {
      error = e.message
    }
  }

  function ago(unix) {
    if (!unix) return '-'
    const sec = Math.max(0, Math.floor(Date.now() / 1000 - unix))
    if (sec < 60) return '刚刚'
    if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`
    if (sec < 86400) return `${Math.floor(sec / 3600)} 小时前`
    if (sec < 86400 * 30) return `${Math.floor(sec / 86400)} 天前`
    return new Date(unix * 1000).toISOString().slice(0, 10)
  }

  $effect(() => {
    refreshMeta()
  })

  $effect(() => {
    unreadOnly
    refreshPosts()
  })
</script>

<div class="app">
  <header>
    <div class="brand">
      <h1>rdread</h1>
      {#if health}
        <span class="ver">{health.version}</span>
      {/if}
    </div>
    {#if stats}
      <div class="counters">
        <span><b>{stats.posts}</b> 帖子</span>
        <span><b>{stats.unread}</b> 未读</span>
        <span><b>{stats.enabled_sources}</b> 启用订阅</span>
      </div>
    {/if}
  </header>

  {#if error}
    <p class="error">{error}</p>
  {/if}

  <div class="body">
    <aside>
      <h2>订阅源</h2>
      {#if sources.length === 0}
        <p class="hint">还没有订阅源：<code>rdread source add r/golang</code></p>
      {:else}
        <ul class="sources">
          {#each sources as s (s.id)}
            <li class:off={!s.enabled}>
              <span class="name">{s.name}</span>
              <span class="meta" class:bad={s.error_streak > 0}>
                {s.error_streak > 0 ? `失败 ${s.error_streak} 次` : ago(s.last_ok_at)}
              </span>
            </li>
          {/each}
        </ul>
      {/if}
    </aside>

    <main>
      <div class="toolbar">
        <label>
          <input type="checkbox" bind:checked={unreadOnly} />
          只看未读
        </label>
        <span class="meta">{loading ? '加载中…' : `${posts.length} 条`}</span>
      </div>

      {#if posts.length === 0}
        <p class="hint">没有帖子。执行 <code>rdread sync</code> 抓取，或先 <code>rdread doctor</code> 检查凭证。</p>
      {:else}
        <ul class="posts">
          {#each posts as p (p.id)}
            <li class:unread={!p.read} class:active={selected && selected.id === p.id}>
              <button onclick={() => openPost(p.id)}>
                <span class="title">{p.title}</span>
                <span class="line">
                  r/{p.subreddit} · {p.score} 分 · {p.num_comments} 评论 · {ago(p.created_utc)}
                  {#if p.flair}<span class="flair">{p.flair}</span>{/if}
                </span>
              </button>
            </li>
          {/each}
        </ul>
      {/if}
    </main>

    <section class="reader">
      {#if selected}
        <h2>{selected.title}</h2>
        <p class="line">
          r/{selected.subreddit}
          {#if selected.author}· u/{selected.author}{/if}
          · {selected.score} 分 · {selected.num_comments} 评论 · {ago(selected.created_utc)}
        </p>
        <p class="line">
          <a href={'https://www.reddit.com' + selected.permalink} target="_blank" rel="noreferrer">
            在 Reddit 打开
          </a>
          {#if selected.url && !selected.is_self}· <a href={selected.url} target="_blank" rel="noreferrer">原始链接</a>{/if}
        </p>
        {#if selected.selftext}
          <pre class="text">{selected.selftext}</pre>
        {:else}
          <p class="hint">这是一条外链帖，正文请到原站查看。</p>
        {/if}
      {:else}
        <p class="hint">从中间选一条帖子开始阅读。</p>
      {/if}
    </section>
  </div>
</div>

<style>
  :global(body) {
    margin: 0;
    background: #0f1115;
    color: #e6e8eb;
    font-family: ui-sans-serif, system-ui, -apple-system, 'Segoe UI', 'Noto Sans SC', sans-serif;
    font-size: 14px;
  }
  .app {
    height: 100vh;
    display: flex;
    flex-direction: column;
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0.75rem 1.25rem;
    border-bottom: 1px solid #23262d;
    flex: 0 0 auto;
  }
  .brand {
    display: flex;
    align-items: baseline;
    gap: 0.5rem;
  }
  h1 {
    margin: 0;
    font-size: 1.05rem;
    letter-spacing: -0.01em;
  }
  .ver {
    color: #6b7280;
    font-size: 0.75rem;
  }
  .counters {
    display: flex;
    gap: 1.25rem;
    color: #8b93a1;
    font-size: 0.8rem;
  }
  .counters b {
    color: #e6e8eb;
  }
  .error {
    margin: 0;
    padding: 0.5rem 1.25rem;
    background: #3b1d1d;
    color: #fca5a5;
    font-size: 0.8rem;
  }
  .body {
    flex: 1 1 auto;
    display: grid;
    grid-template-columns: 15rem minmax(20rem, 1fr) minmax(22rem, 1.2fr);
    min-height: 0;
  }
  aside, main, .reader {
    min-height: 0;
    overflow-y: auto;
    padding: 0.9rem 1rem;
  }
  aside {
    border-right: 1px solid #23262d;
  }
  main {
    border-right: 1px solid #23262d;
  }
  h2 {
    font-size: 0.72rem;
    text-transform: uppercase;
    letter-spacing: 0.08em;
    color: #8b93a1;
    margin: 0 0 0.7rem;
  }
  .hint {
    color: #6b7280;
    font-size: 0.82rem;
    line-height: 1.7;
  }
  code {
    background: rgba(255, 255, 255, 0.07);
    padding: 0.1em 0.35em;
    border-radius: 0.25em;
    font-size: 0.85em;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .sources li {
    display: flex;
    justify-content: space-between;
    gap: 0.5rem;
    padding: 0.35rem 0.5rem;
    border-radius: 0.35rem;
    font-size: 0.82rem;
  }
  .sources li:hover {
    background: rgba(255, 255, 255, 0.04);
  }
  .sources .off {
    opacity: 0.45;
  }
  .meta {
    color: #6b7280;
    font-size: 0.75rem;
    white-space: nowrap;
  }
  .meta.bad {
    color: #f87171;
  }
  .toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 0.6rem;
    color: #8b93a1;
    font-size: 0.78rem;
  }
  .toolbar label {
    display: flex;
    align-items: center;
    gap: 0.35rem;
    cursor: pointer;
  }
  .posts li {
    border-radius: 0.4rem;
    margin-bottom: 0.15rem;
  }
  .posts li.active {
    background: rgba(96, 165, 250, 0.12);
  }
  .posts button {
    display: block;
    width: 100%;
    text-align: left;
    background: none;
    border: 0;
    color: inherit;
    font: inherit;
    padding: 0.45rem 0.55rem;
    cursor: pointer;
    border-radius: 0.4rem;
  }
  .posts li:hover button {
    background: rgba(255, 255, 255, 0.04);
  }
  .posts .title {
    display: block;
    line-height: 1.45;
    margin-bottom: 0.2rem;
  }
  .posts li.unread .title {
    font-weight: 600;
  }
  .posts li.unread .title::before {
    content: '';
    display: inline-block;
    width: 0.4rem;
    height: 0.4rem;
    border-radius: 50%;
    background: #60a5fa;
    margin-right: 0.4rem;
    vertical-align: middle;
  }
  .posts .line,
  .reader .line {
    color: #6b7280;
    font-size: 0.75rem;
    display: block;
    margin: 0 0 0.4rem;
  }
  .flair {
    margin-left: 0.4rem;
    padding: 0.05em 0.4em;
    border-radius: 0.25em;
    background: rgba(96, 165, 250, 0.15);
    color: #93c5fd;
  }
  .reader h2 {
    font-size: 1.05rem;
    text-transform: none;
    letter-spacing: 0;
    color: #e6e8eb;
    line-height: 1.45;
    margin-bottom: 0.5rem;
  }
  .reader a {
    color: #60a5fa;
    text-decoration: none;
  }
  .reader a:hover {
    text-decoration: underline;
  }
  .text {
    white-space: pre-wrap;
    word-break: break-word;
    font-family: inherit;
    line-height: 1.75;
    margin: 0.8rem 0 0;
    color: #c3c9d2;
  }
  @media (max-width: 1100px) {
    .body {
      grid-template-columns: 12rem 1fr;
    }
    .reader {
      display: none;
    }
  }
</style>
