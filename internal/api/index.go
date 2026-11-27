package api

// indexHTML is a tiny self-contained demo client: search, list, and stream
// straight from the proxy endpoint so it works even where googlevideo is not
// directly reachable.
const indexHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>hyper-dlp</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  body { margin: 0; font: 15px/1.5 system-ui, -apple-system, Segoe UI, sans-serif;
         background: #0e0f13; color: #e7e9ee; }
  header { padding: 22px 20px 12px; max-width: 820px; margin: 0 auto; }
  h1 { margin: 0 0 2px; font-size: 20px; letter-spacing: -.2px; }
  p.sub { margin: 0 0 16px; color: #9aa0ac; font-size: 13px; }
  form { display: flex; gap: 8px; }
  input[type=search] { flex: 1; padding: 11px 13px; border-radius: 9px;
      border: 1px solid #2a2e37; background: #16181e; color: inherit; font: inherit; }
  input:focus { outline: none; border-color: #5b6cff; }
  button { padding: 11px 16px; border-radius: 9px; border: 0; background: #5b6cff;
      color: #fff; font: inherit; font-weight: 600; cursor: pointer; }
  button:hover { background: #4a5bf0; }
  main { max-width: 820px; margin: 0 auto; padding: 8px 20px 120px; }
  .row { display: flex; align-items: center; gap: 12px; padding: 9px 10px;
      border-radius: 9px; cursor: pointer; }
  .row:hover { background: #171922; }
  .row img { width: 44px; height: 44px; border-radius: 6px; object-fit: cover; flex: 0 0 auto; }
  .meta { min-width: 0; }
  .t { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; font-weight: 500; }
  .s { font-size: 12.5px; color: #9aa0ac; white-space: nowrap; overflow: hidden;
       text-overflow: ellipsis; }
  .dur { margin-left: auto; color: #6f7684; font-size: 12.5px; font-variant-numeric: tabular-nums; }
  .empty { color: #6f7684; padding: 24px 10px; }
  .err { color: #ff6b6b; padding: 12px 10px; }
  footer { position: fixed; left: 0; right: 0; bottom: 0; background: #14161c;
      border-top: 1px solid #23262f; padding: 12px 20px; }
  .bar { max-width: 820px; margin: 0 auto; display: flex; align-items: center; gap: 14px; }
  audio { width: 100%; }
  .now { font-size: 13px; color: #c7ccd6; min-width: 0; overflow: hidden;
      text-overflow: ellipsis; white-space: nowrap; }
</style>
</head>
<body>
<header>
  <h1>hyper-dlp</h1>
  <p class="sub">Lightweight YouTube Music API &amp; player &mdash; search, then play.</p>
  <form id="f">
    <input id="q" type="search" placeholder="Search songs, artists, albums&#8230;" autocomplete="off">
    <button>Search</button>
  </form>
</header>
<main><div id="out" class="empty">Search to begin.</div></main>
<footer><div class="bar">
  <div class="now" id="now">Nothing playing</div>
  <audio id="a" controls preload="none" style="flex:1"></audio>
</div></footer>
<script>
const out = document.getElementById('out');
const a = document.getElementById('a');
const now = document.getElementById('now');
const esc = s => (s||'').replace(/[&<>"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]));

document.getElementById('f').addEventListener('submit', async e => {
  e.preventDefault();
  const q = document.getElementById('q').value.trim();
  if (!q) return;
  out.className = 'empty';
  out.textContent = 'Searching\u2026';
  try {
    const r = await fetch('/search?limit=20&q=' + encodeURIComponent(q));
    const data = await r.json();
    if (data.error) throw new Error(data.error);
    render(data.results || []);
  } catch (err) {
    out.className = 'err';
    out.textContent = 'Error: ' + err.message;
  }
});

function render(items) {
  if (!items.length) { out.className = 'empty'; out.textContent = 'No results.'; return; }
  out.className = '';
  out.innerHTML = '';
  for (const it of items) {
    const div = document.createElement('div');
    div.className = 'row';
    const sub = [it.artists, it.album].filter(Boolean).join(' \u00b7 ');
    div.innerHTML = '<img loading="lazy" src="' + esc(it.thumbnail) + '" alt="">' +
      '<div class="meta"><div class="t">' + esc(it.title) + '</div>' +
      '<div class="s">' + esc(sub) + '</div></div>' +
      '<div class="dur">' + esc(it.duration || '') + '</div>';
    if (it.video_id) {
      div.addEventListener('click', () => {
        now.textContent = it.title + (it.artists ? ' \u00b7 ' + it.artists : '');
        a.src = '/stream/' + encodeURIComponent(it.video_id) + '/audio';
        a.play().catch(() => {});
      });
    }
    out.appendChild(div);
  }
}
</script>
</body>
</html>
`
