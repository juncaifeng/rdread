<script>
  let health = $state(null)
  let error = $state('')

  $effect(() => {
    fetch('/health')
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
      .then((d) => (health = d))
      .catch((e) => (error = e.message))
  })
</script>

<main>
  <h1>rdread</h1>
  <p class="tag">Reddit 订阅与阅读工具 · 脚手架</p>

  <section>
    <h2>后端状态</h2>
    {#if health}
      <p class="ok">● 正常 · 版本 {health.version}</p>
    {:else if error}
      <p class="err">● 连接失败：{error}</p>
    {:else}
      <p class="wait">● 检查中…</p>
    {/if}
  </section>

  <section>
    <h2>下一步</h2>
    <p>界面与接口按 <code>docs/design.md</code> 的 M1–M4 里程碑逐步接入，顺序为：</p>
    <ol>
      <li>订阅源列表与健康状态</li>
      <li>帖子列表与阅读</li>
      <li>抓取流水与额度仪表</li>
      <li>过滤规则试运行</li>
    </ol>
  </section>
</main>

<style>
  :global(body) {
    margin: 0;
    min-height: 100vh;
    background: #0f1115;
    color: #e6e8eb;
    font-family: ui-sans-serif, system-ui, -apple-system, 'Segoe UI', sans-serif;
  }
  main {
    max-width: 46rem;
    margin: 0 auto;
    padding: 3rem 1.5rem 4rem;
    line-height: 1.7;
  }
  h1 {
    margin: 0;
    font-size: 1.8rem;
    letter-spacing: -0.02em;
  }
  h2 {
    font-size: 0.8rem;
    text-transform: uppercase;
    letter-spacing: 0.08em;
    color: #8b93a1;
    margin: 2.2rem 0 0.6rem;
  }
  .tag {
    color: #8b93a1;
    margin: 0.4rem 0 0;
  }
  .ok { color: #4ade80; }
  .err { color: #f87171; }
  .wait { color: #8b93a1; }
  code {
    padding: 0.12em 0.4em;
    border-radius: 0.3em;
    background: rgba(255, 255, 255, 0.08);
    font-size: 0.9em;
  }
  ol { padding-left: 1.2rem; color: #c3c9d2; }
  p { color: #c3c9d2; }
</style>
