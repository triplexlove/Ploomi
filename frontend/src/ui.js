/* Ploomi 的界面：主窗口（便当盒）与菜单栏快捷面板。
   页面结构、便当盒布局和交互沿用原型（原型/Ploomi-可交互原型.html）里验证过的做法；
   数据来自 Go 整理好的视图模型，所有动作通过 bridge（model.ts 里的接口）完成。 */
import { present, presentService } from './present';

const $ = (sel, root = document) => root.querySelector(sel);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const icon = (id, cls = 'icon') => `<svg class="${cls}" aria-hidden="true"><use href="#${id}"/></svg>`;
const VIEWBOX = { 'logo-generic': '0 0 256 256' };
const logo = (id) => `<svg class="logo" viewBox="${VIEWBOX[id] || '0 0 128 128'}" aria-hidden="true"><use href="#${id}"/></svg>`;

// 认得出的运行时各有 Logo；其余（Bun、Ruby、PHP、.NET…）用通用图标
const RUNTIME = {
  node: { name: 'Node.js', logo: 'logo-nodejs' },
  go: { name: 'Go', logo: 'logo-go' },
  java: { name: 'Java', logo: 'logo-java' },
  python: { name: 'Python', logo: 'logo-python' },
  docker: { name: 'Docker', logo: 'logo-docker' },
  bun: { name: 'Bun', logo: 'logo-generic' }, deno: { name: 'Deno', logo: 'logo-generic' }, ruby: { name: 'Ruby', logo: 'logo-generic' },
  php: { name: 'PHP', logo: 'logo-generic' }, dotnet: { name: '.NET', logo: 'logo-generic' }, rust: { name: 'Rust', logo: 'logo-generic' },
  other: { name: '其他', logo: 'logo-generic' },
};
const rt = (key) => RUNTIME[key] || RUNTIME.other;
const OWNER = { ai: 'AI 会话', terminal: '终端', orphan: '孤儿', background: '后台进程', docker: 'Docker' };
const STATUS = { running: '运行中', starting: '启动中', error: '异常', stopping: '停止中' };
const FILTER_LABEL = { all: '所有服务', running: '运行中', starting: '启动中', error: '异常', orphan: '孤儿' };

/** @param {import('./model').Bridge} bridge @param {{ screen: 'main' | 'panel', hotkeyLabel?: string }} opts */
export function startUI(bridge, { screen, hotkeyLabel: initialHotkey = '⌥Space' } = {}) {
  const inPanel = screen === 'panel';
  let hotkeyLabel = initialHotkey;
  let raw = null;        // 最近一次快照（Go 的视图模型）
  let data = [];         // 整理成显示样子的项目列表
  let now = new Date();
  const pendingStops = new Set();   // 已发出停止请求、还没返回的服务
  const state = {
    theme: 'light', view: 'loading', groupBy: 'project', filter: 'all', project: null,
    query: '', collapsed: new Set(['unassigned']), stopping: new Set(),
    popover: null, dialog: null, menu: null, scanNote: '刚刚扫描', staleTime: '', scanMessage: '',
  };
  try {
    const saved = JSON.parse(localStorage.getItem('ploomi.ui') || '{}');
    if (saved.groupBy === 'runtime') state.groupBy = 'runtime';
    if (Array.isArray(saved.collapsed)) state.collapsed = new Set(saved.collapsed);
  } catch (_) { /* 没有保存过 */ }
  const persist = () => { try { localStorage.setItem('ploomi.ui', JSON.stringify({ groupBy: state.groupBy, collapsed: [...state.collapsed] })); } catch (_) { /* 忽略 */ } };

  const root = document.documentElement;
  const win = $('#window'), main = $('#main'), panel = $('#panel');

  /* ---------- 数据 ---------- */
  function rebuild() {
    now = new Date();
    data = raw ? present(raw, now) : [];
    const live = new Set(pendingStops);
    if (raw) for (const p of data) for (const s of p.services) if (s.ids.some((id) => raw.stopping.includes(id))) live.add(s.id);
    state.stopping = live;
  }
  let lastSig = '';     // 上次画出来时数据的样子；快照隔几秒就来一次，内容没变就不重画
  function applySnapshot(snapshot) {
    raw = snapshot;
    rebuild();
    // 扫描失败时继续显示上一份结果，顶部加提示条
    const view = raw.scan.failed ? 'error' : 'data';
    const sig = JSON.stringify([data.map((p) => [p.id, p.services]), raw.scan, [...state.stopping].sort()]);
    const unchanged = sig === lastSig && state.view === view;
    lastSig = sig;
    state.view = view;
    state.staleTime = raw.scan.failed ? formatStale(raw) : '';
    state.scanMessage = raw.scan.message || '';
    state.scanNote = '刚刚扫描';
    if (state.project && !data.some((p) => p.id === state.project)) state.project = null;
    // 重画会打断悬停提示、文字选择和面板里正在输入的搜索框，所以内容没变时只刷新工具栏的文字
    if (unchanged) renderToolbar(); else renderAll();
  }
  function formatStale(s) {
    const d = new Date(s.scan.since || s.generatedAt);
    return isNaN(d.getTime()) ? '上次' : `${d.getHours()}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`;
  }
  function allServices() { const out = []; for (const p of data) for (const s of p.services) out.push({ p, s }); return out; }
  function find(id) { return allServices().find((it) => it.s.id === id); }
  const urlOf = (s) => s.url || `http://localhost:${s.ports[0]}`;
  const ownerText = (s) => s.owner === 'ai' ? `AI 会话（${s.agent}）` : OWNER[s.owner];
  const statusOf = (s) => state.stopping.has(s.id) ? 'stopping' : s.status;
  function counts() {
    const c = { all: 0, running: 0, starting: 0, error: 0, orphan: 0 };
    for (const { s } of allServices()) { c.all++; if (s.status in c) c[s.status]++; if (s.owner === 'orphan') c.orphan++; }
    return c;
  }
  function matches(s, p) {
    const q = state.query.trim().toLowerCase();
    if (!q) return true;
    return [s.label, p.name, p.path, s.ports.join(' '), rt(s.runtime).name, s.runtime, s.cmd, OWNER[s.owner]].join(' ').toLowerCase().includes(q);
  }
  function passFilter(s) { return state.filter === 'all' || (state.filter === 'orphan' ? s.owner === 'orphan' : s.status === state.filter); }
  function visible() { return allServices().filter(({ s, p }) => passFilter(s) && matches(s, p) && (!state.project || p.id === state.project)); }
  function groups(list = visible()) {
    if (state.groupBy === 'runtime') {
      const map = new Map();
      for (const it of list) {
        const key = it.s.runtime || 'other';
        if (!map.has(key)) map.set(key, { key, kind: 'runtime', runtime: key, name: rt(key).name, items: [] });
        map.get(key).items.push(it);
      }
      return [...map.values()].sort((a, b) => b.items.length - a.items.length);
    }
    const map = new Map();
    for (const p of data) {
      const items = list.filter((it) => it.p.id === p.id);
      if (items.length) map.set(p.id, { key: p.id, kind: p.kind, project: p, name: p.name, items });
    }
    return [...map.values()];
  }
  const viewTitle = () => (state.project ? data.find((x) => x.id === state.project)?.name || '项目' : FILTER_LABEL[state.filter]);

  /* ---------- 侧边栏 ---------- */
  // 项目是一根拾到的羽毛：项目头像用羽毛，Docker / 运行时用各自的 logo，未归类用问号
  function avatarFor(g) {
    if (g.kind === 'runtime' || g.kind === 'docker') return `<span class="avatar logo">${logo(rt(g.kind === 'docker' ? 'docker' : g.runtime).logo)}</span>`;
    if (g.kind === 'unassigned') return `<span class="avatar">${icon('i-help')}</span>`;
    return `<span class="avatar feather">${icon('i-feather')}</span>`;
  }
  function renderSidebar() {
    if (inPanel) return;
    const c = counts();
    const cur = (on) => `aria-current="${on ? 'true' : 'false'}"`;
    const dotItem = (key, label, n) => `<button type="button" class="side-item${n ? '' : ' is-muted'}" data-filter="${key}" ${cur(state.filter === key && !state.project)}><span class="side-dot ${key}"><span class="dot"></span></span>${label}<span class="count">${n}</span></button>`;
    const projects = data.map((p) => `<button type="button" class="side-item" data-project="${esc(p.id)}" title="${esc(p.name)}" ${cur(state.project === p.id)}>${avatarFor({ kind: p.kind, runtime: null })}<span class="name">${esc(p.name)}</span><span class="count">${p.services.length}</span></button>`).join('');
    $('#sidebar').innerHTML = `
      <div class="brand"><span class="brand-icon">${icon('i-mark')}</span>Ploomi</div>
      <div class="side-scroll">
        <div class="side-label">视图</div>
        <div class="side-card">
          ${dotItem('all', '所有服务', c.all)}
          ${dotItem('running', '运行中', c.running)}
          ${dotItem('starting', '启动中', c.starting)}
          ${dotItem('error', '异常', c.error)}
          <button type="button" class="side-item${c.orphan ? '' : ' is-muted'}" data-filter="orphan" ${cur(state.filter === 'orphan' && !state.project)}><span class="side-dot">${icon('i-terminal')}</span>孤儿<span class="count">${c.orphan}</span></button>
        </div>
        <div class="side-label">项目</div>
        <div class="side-card">${projects || '<div class="side-empty">暂时没有项目</div>'}</div>
      </div>
      <div class="side-foot">
        <div class="sync${state.view === 'error' ? ' is-error' : ''}"><span class="dot"></span>${state.view === 'error' ? `扫描失败 · 显示 ${state.staleTime} 的结果` : '实时 · 自动刷新'}</div>
        <div class="hint"><kbd>${esc(hotkeyLabel)}</kbd>随时打开快捷面板</div>
        <button type="button" class="side-item" data-action="settings">${icon('i-sliders')}设置…<kbd>⌘,</kbd></button>
      </div>`;
  }

  /* ---------- 工具栏 ---------- */
  function renderToolbar() {
    if (inPanel) return;
    const vis = visible();
    let sub;
    if (state.view === 'loading') sub = '正在读取端口列表…';
    else if (state.view === 'error') sub = `读取失败 · 下方是 ${state.staleTime} 的结果`;
    else sub = `${vis.length} 个服务 · ${groups(vis).length} 个分组 · ${state.scanNote}`;
    // 只看一个项目时，标题前给一个返回入口（窄窗口里侧边栏是藏起来的）
    $('#backBtn').hidden = !state.project;
    $('#viewTitle').textContent = viewTitle() + (state.groupBy === 'runtime' ? ' · 按运行时' : '');
    $('#viewSub').textContent = sub;
    for (const b of $('#groupBy').querySelectorAll('button')) b.setAttribute('aria-pressed', String(b.dataset.group === state.groupBy));
    if ($('#search').value !== state.query) $('#search').value = state.query;
    // 有关键词时右边的 ⌘F 提示换成清除按钮
    const box = $('#search').parentElement;
    $('[data-clear-search]', box).hidden = !state.query;
    $('kbd', box).hidden = Boolean(state.query);
  }

  /* ---------- 主区域 ---------- */
  function statusHTML(s) {
    const st = statusOf(s);
    let text = STATUS[st];
    if (st === 'error' && s.error) text += ` ${s.error}`;
    if (st === 'starting') text += ` ${s.uptime}`;
    return `<span class="status ${st}" role="img" aria-label="${esc(text)}"><span class="dot"></span><span class="label">${esc(text)}</span></span>`;
  }
  function rowHTML({ p, s }, cls = '') {
    const st = statusOf(s);
    const sub = state.groupBy === 'runtime' ? p.name : `${s.owner === 'ai' ? 'AI 会话' : OWNER[s.owner]} · ${s.uptime || '刚刚启动'}`;
    const ports = s.ports.map((x) => `:${x}`).join(' ');
    const open = state.popover === s.id;
    return `<div class="row${st === 'stopping' ? ' is-stopping' : ''}${open ? ' is-open' : ''}${cls}" data-service="${s.id}">
    <span class="logo-tile">${logo(rt(s.runtime).logo)}</span>
    <div class="row-body">
      <button type="button" class="row-open" data-open="${s.id}" title="在浏览器中打开 ${urlOf(s)}">
        <span class="row-title"><span class="name" title="${esc(s.label)}">${esc(s.label)}</span>${s.primary ? `<span class="entry" role="img" aria-label="主入口" title="主入口：打开项目时默认打开的服务">${icon('i-star')}<span class="label" aria-hidden="true">主入口</span></span>` : ''}</span>
        <span class="row-sub" title="${esc(sub)}">${esc(sub)}</span>
      </button>
      <span class="row-actions">
        <button type="button" class="act" data-copy="${s.id}" aria-label="复制地址 ${urlOf(s)}" title="复制地址">${icon('i-link')}</button>
        <button type="button" class="act" data-detail="${s.id}" aria-label="查看 ${esc(s.label)} 的详情" aria-expanded="${open}" aria-haspopup="dialog" title="详情">${icon('i-info')}</button>
        <button type="button" class="act danger" data-stop="${s.id}" aria-label="停止 ${esc(s.label)}" title="停止">${icon('i-stop')}</button>
      </span>
    </div>
    <div class="row-side"><span class="port">${esc(ports)}</span>${statusHTML(s)}</div>
  </div>`;
  }
  const parentOf = (path) => { const i = path.lastIndexOf('/'); return i > 0 ? path.slice(0, i) : path; };
  function coverHTML(g) {
    const ports = g.items.flatMap(({ s }) => s.ports).map((x) => `:${x}`);
    const more = ports.length > 4 ? ` +${ports.length - 4}` : '';
    return `<div class="cover">${avatarFor(g)}<span class="cover-n">${g.items.length} 个服务</span><code class="cover-ports">${esc(ports.slice(0, 4).join(' '))}${more}</code></div>`;
  }
  function groupHTML(g) {
    const isRuntime = g.kind === 'runtime';
    const n = g.items.length;
    // 按服务数量决定格子的大小：1 个是小格，2–3 个是宽格，4 个以上铺满一行；
    // c3 的格子（3 个，或 5 个以上）在够宽时分三栏，其余分两栏
    const shape = (n === 1 ? ' solo' : n >= 4 ? ' wide' : ' multi') + (n === 3 || n >= 5 ? ' c3' : '');
    const title = isRuntime ? g.name : g.project.name;
    const full = isRuntime ? `${n} 个服务` : g.project.path;
    const loc = isRuntime ? full : g.kind === 'docker' ? 'Docker' : g.kind === 'unassigned' ? '认不出项目目录的服务' : g.project.dir;
    const tag = !isRuntime && g.project.temporary ? `<span class="tag">临时项目</span>` : '';
    const collapsed = state.collapsed.has(g.key);
    const body = collapsed ? coverHTML(g) : `<div class="rows">${g.items.map((it) => rowHTML(it, n === 1 ? ' feat' : '')).join('')}</div>`;
    return `<section class="card${shape}" data-group="${esc(g.key)}" aria-label="${esc(title)}">
    <header class="card-head">
      <button type="button" class="card-toggle" data-toggle="${esc(g.key)}" aria-expanded="${!collapsed}">${icon('i-chev', 'icon card-chev')}${avatarFor(g)}
        <div class="card-titles"><h2 class="card-name"><span class="name" title="${esc(title)}">${esc(title)}</span></h2><div class="card-path" title="${esc(full)}"><span class="loc">${esc(loc)}</span>${tag}</div></div>
        <span class="card-count">${n}</span>
      </button>
      <button type="button" class="icon-btn" data-menu="group" data-key="${esc(g.key)}" aria-label="${esc(title)} 的更多操作" aria-haspopup="menu" aria-expanded="false">${icon('i-more')}</button>
    </header>
    ${body}
  </section>`;
  }
  function overviewHTML(gs) {
    const c = counts();
    const items = gs.flatMap((g) => g.items);
    const attn = items.filter(({ s }) => ['error', 'starting'].includes(statusOf(s))).sort((a, b) => (a.s.status === 'error' ? 0 : 1) - (b.s.status === 'error' ? 0 : 1));
    const orphan = items.filter(({ s }) => s.owner === 'orphan').length;
    const byProject = state.groupBy === 'runtime';
    const chipMap = new Map();
    for (const { s, p } of items) { const k = byProject ? p.id : s.runtime || 'other'; if (!chipMap.has(k)) chipMap.set(k, { n: 0, p, rt: k }); chipMap.get(k).n++; }
    const all = [...chipMap].sort((a, b) => b[1].n - a[1].n);
    // 按运行时分组时芯片是项目，项目可能很多：只列前 7 个，其余在左侧列表里
    const shown = byProject ? all.slice(0, 7) : all;
    const rest = all.length - shown.length;
    const chips = shown.map(([k, { n, p, rt: r }]) => byProject
      ? `<button type="button" class="ov-chip" data-project="${esc(k)}" title="只看 ${esc(p.name)}">${avatarFor({ kind: p.kind, runtime: null })}<span class="name">${esc(p.name)}</span><span class="n">${n}</span></button>`
      : `<button type="button" class="ov-chip" data-rt="${esc(k)}" title="按运行时分组并定位到 ${esc(rt(r).name)}"><span class="logo-tile">${logo(rt(r).logo)}</span><span class="name">${esc(rt(r).name)}</span><span class="n">${n}</span></button>`).join('')
      + (rest ? `<span class="ov-more" title="其余项目在左侧列表里">+${rest} 个项目</span>` : '');
    const list = attn.length || orphan
      ? attn.map(({ s }) => `<button type="button" class="ov-item" data-detail="${s.id}"><span class="logo-tile">${logo(rt(s.runtime).logo)}</span><span class="name">${esc(s.label)}</span><span class="why ${esc(statusOf(s))}">${esc(statusOf(s) === 'error' ? `异常${s.error ? ` ${s.error}` : ''}` : `启动中 ${s.uptime}`)}</span></button>`).join('')
        + (orphan ? `<button type="button" class="ov-item" data-filter="orphan">${icon('i-terminal')}<span class="name">${orphan} 个孤儿</span><span class="why orphan">启动者已退出</span></button>` : '')
      : `<span class="ov-ok">${icon('i-check')}没有需要处理的服务</span>`;
    return `<section class="ov" aria-label="概览">
    <div class="ov-stat"><span class="ov-num">${c.running}</span><span class="ov-cap"><b>运行中</b><span><span class="dot"></span>共 ${c.all} 个服务</span></span></div>
    <div class="ov-attn"><span class="ov-label">需要注意${attn.length || orphan ? ` ${attn.length + (orphan ? 1 : 0)}` : ''}</span><div class="ov-list">${list}</div></div>
    <div class="ov-chips">${chips}</div>
  </section>`;
  }
  function skeletonBento() {
    const bar = (w, h = 13) => `<div class="sk" style="width:${w};height:${h}px"></div>`;
    const head = `<div style="display:flex;gap:9px;align-items:center">${bar('26px', 26)}${bar('46%')}</div>`;
    const line = `<div style="display:flex;gap:10px;align-items:center">${bar('34px', 34)}${bar('52%')}${bar('52px', 22)}</div>`;
    const solo = `${head}<div style="display:flex;gap:12px;align-items:center;padding:6px 10px 10px 8px">${bar('48px', 48)}${bar('56%')}</div><div style="display:flex;justify-content:space-between;padding:0 10px 10px 8px">${bar('64px', 27)}${bar('52px', 12)}</div>`;
    const duo = `${head}${line}${line}`;
    return `<div class="bento" aria-hidden="true">
    <div class="card sk-tile" style="flex:1 1 100%;flex-direction:row;align-items:center;gap:24px">${bar('120px', 30)}${bar('260px', 30)}${bar('220px', 30)}</div>
    <div class="card sk-tile" style="flex-basis:calc((100% - 12px)*2/3 - 1px)">${duo}</div>
    <div class="card sk-tile">${solo}</div>
    <div class="card sk-tile">${solo}</div><div class="card sk-tile">${solo}</div><div class="card sk-tile">${solo}</div>
    <div class="card sk-tile" style="flex-basis:calc((100% - 12px)*2/3 - 1px)">${duo}</div><div class="card sk-tile">${solo}</div>
    <div class="card sk-tile" style="flex-basis:100%">${head}${line}${line}${line}</div>
  </div>`;
  }
  function stateHTML(mark, title, body, actions) {
    return `<div class="state"><div class="state-mark">${icon(mark)}</div><h2>${title}</h2><p>${body}</p><div class="actions">${actions}</div></div>`;
  }
  const emptyHTML = () => stateHTML('i-bird', 'Ploomi 还没拾到新的羽毛',
    '启动一个本地站点（如 npm&nbsp;run&nbsp;dev 或 go&nbsp;run&nbsp;.），它开始监听端口并响应 HTTP 后，就会像羽毛一样落到这里。',
    `<button type="button" class="btn primary" data-rescan>重新扫描</button>`);
  function noResultHTML() {
    const q = state.query.trim();
    if (q) return stateHTML('i-search', `没有找到与“${esc(q)}”匹配的服务`, '可以按项目名、端口号（如 5173）、路径或运行时（如 node）搜索。', `<button type="button" class="btn" data-clear-search>清除搜索</button>`);
    return stateHTML('i-check', `现在没有${FILTER_LABEL[state.filter]}的服务`, '状态在每次扫描时更新，一旦出现会自动列到这里。', `<button type="button" class="btn" data-filter="all">查看所有服务</button>`);
  }
  function renderMain() {
    if (inPanel) return;
    if (state.view === 'loading') { main.innerHTML = `<div role="status" class="sr-only">正在读取端口列表</div>${skeletonBento()}`; return; }
    if (counts().all === 0) {
      main.innerHTML = state.view === 'error'
        ? stateHTML('i-alert', '无法读取正在监听的端口', `${esc(state.scanMessage || 'lsof 没有返回结果')}。Ploomi 依赖系统工具 lsof 发现服务。`, `<button type="button" class="btn primary" data-rescan>重试</button>`)
        : emptyHTML();
      return;
    }
    const gs = groups();
    if (!gs.length) { main.innerHTML = noResultHTML(); return; }
    const stale = state.view === 'error';
    const banner = stale
      ? `<div class="banner" role="alert">${icon('i-alert')}<div class="banner-text"><strong>无法读取正在监听的端口</strong><span>${esc(state.scanMessage)}</span><span>下方显示的是 ${state.staleTime} 的结果，可能已经过时。</span></div><div class="actions"><button type="button" class="btn" data-rescan>重试</button></div></div>`
      : '';
    const orphanCount = gs.reduce((n, g) => n + g.items.filter((it) => it.s.owner === 'orphan').length, 0);
    const notice = state.filter === 'orphan' && orphanCount
      ? `<div class="notice">${icon('i-terminal')}<p>${orphanCount} 个服务的启动者已经退出，它们仍在占用端口。</p><button type="button" class="btn danger" data-clean>清理全部孤儿…</button></div>`
      : '';
    // 概览格只在“看全部”时出现：筛选、搜索或只看一个项目时，它总结的已经不是屏幕上的内容
    const overview = state.filter === 'all' && !state.project && !state.query.trim() ? overviewHTML(gs) : '';
    main.innerHTML = banner + notice + `<div class="bento${state.project ? ' single' : ''}${stale ? ' is-stale' : ''}">${overview}${gs.map(groupHTML).join('')}</div>`;
  }

  /* ---------- 详情浮层 ---------- */
  function popoverHTML({ s }) {
    const isDocker = s.owner === 'docker';
    return `<div class="pop-head"><span class="logo-tile">${logo(rt(s.runtime).logo)}</span><h3>${esc(s.label)}</h3><button type="button" class="icon-btn" data-pop-close aria-label="关闭详情">${icon('i-close')}</button></div>
    <div class="pop-url"><code>${urlOf(s)}</code><button type="button" class="btn" data-copy="${s.id}">复制</button></div>
    <dl class="dl">
      <dt>${isDocker ? '容器' : '进程'}</dt><dd>${esc(s.proc)}</dd>
      <dt>命令</dt><dd><code>${esc(s.cmd)}</code></dd>
      <dt>${isDocker ? '映射' : '目录'}</dt><dd>${isDocker ? esc(s.mapping || '') : `<code>${esc(s.dir)}</code>`}</dd>
      <dt>归属</dt><dd>${esc(ownerText(s))}</dd>
      <dt>启动</dt><dd>${esc(s.started)} · 已运行 ${esc(s.uptime)}</dd>
      <dt>响应</dt><dd>${esc(s.http)}</dd>
    </dl>
    <div class="pop-actions">
      <button type="button" class="btn" data-finder="${s.id}">${isDocker ? '查看容器' : '在 Finder 中显示'}</button>
      <button type="button" class="btn" data-set-primary="${s.id}"${s.primary || isDocker ? ' disabled' : ''}>${s.primary ? '已是主入口' : '设为主入口'}</button>
      <button type="button" class="btn" data-ignore="${s.id}">忽略</button>
      <span class="spacer"></span>
      <button type="button" class="btn danger" data-stop="${s.id}">${isDocker ? '停止容器' : '停止'}</button>
    </div>`;
  }
  function renderPopover() {
    $('#popover')?.remove();
    if (!state.popover) return;
    const host = inPanel ? panel : win;
    const it = find(state.popover);
    const row = it && host.querySelector(`.row[data-service="${CSS.escape(it.s.id)}"]`);
    if (!it || !row) { state.popover = null; return; }
    const el = document.createElement('div');
    el.className = 'popover'; el.id = 'popover'; el.setAttribute('role', 'dialog'); el.setAttribute('aria-label', `${it.s.label} 详情`);
    el.innerHTML = popoverHTML(it);
    host.appendChild(el);
    el.style.maxWidth = `${Math.max(200, host.clientWidth - 20)}px`;
    const r = row.getBoundingClientRect(), w = host.getBoundingClientRect();
    const left = Math.max(10, Math.min(r.left - w.left + 46, w.width - el.offsetWidth - 10));
    let top = r.bottom - w.top + 6;
    if (top + el.offsetHeight > w.height - 10) top = Math.max(10, r.top - w.top - el.offsetHeight - 6);
    el.style.left = `${left}px`; el.style.top = `${top}px`;
    $('[data-copy]', el)?.focus({ preventScroll: true });
  }
  function closePopover(refocus = true) {
    const id = state.popover;
    state.popover = null;
    $('#popover')?.remove();
    for (const row of document.querySelectorAll('.row.is-open')) row.classList.remove('is-open');
    for (const b of document.querySelectorAll('[data-detail]')) b.setAttribute('aria-expanded', 'false');
    if (refocus && id) document.querySelector(`[data-detail="${id}"]`)?.focus({ preventScroll: true });
  }
  function togglePopover(id) {
    if (state.popover === id) { closePopover(); return; }
    closePopover(false);
    state.popover = id;
    if (inPanel) renderPanel(); else renderMain();
    renderPopover();
  }

  /* ---------- 分组菜单与确认对话框 ---------- */
  function closeMenu(refocus = true) {
    const m = state.menu;
    state.menu = null;
    $('#menu')?.remove();
    for (const b of document.querySelectorAll('[data-menu="group"]')) b.setAttribute('aria-expanded', 'false');
    if (refocus && m) document.querySelector(`[data-menu="group"][data-key="${CSS.escape(m)}"]`)?.focus({ preventScroll: true });
  }
  function renderMenu() {
    const requested = state.menu;
    closeMenu(false);
    if (!requested) return;
    state.menu = requested;
    const m = state.menu;
    const g = groups().find((x) => x.key === m);
    const btn = win.querySelector(`[data-menu="group"][data-key="${CSS.escape(m)}"]`);
    if (!g || !btn) { state.menu = null; return; }
    const isRuntime = g.kind === 'runtime';
    const el = document.createElement('div');
    el.className = 'menu'; el.id = 'menu'; el.setAttribute('role', 'menu'); el.setAttribute('aria-label', `${g.name} 的操作`);
    el.innerHTML = [
      isRuntime ? '' : `<button type="button" role="menuitem" data-finder-group="${esc(g.key)}">${icon(g.kind === 'docker' ? 'i-terminal' : 'i-folder')}${g.kind === 'docker' ? '在 Docker 中查看' : '在 Finder 中显示'}</button>`,
      `<button type="button" role="menuitem" data-toggle="${esc(g.key)}">${icon('i-chev')}${state.collapsed.has(g.key) ? '展开' : '收起'}</button>`,
      `<button type="button" role="menuitem" data-ignore-group="${esc(g.key)}">${icon('i-ignore')}忽略${isRuntime ? '这些服务' : g.kind === 'docker' ? '这些容器' : g.kind === 'unassigned' ? '这些服务' : '这个项目'}</button>`,
      `<hr>`,
      `<button type="button" role="menuitem" class="danger" data-stop-group="${esc(g.key)}">${icon('i-stop')}停止全部 ${g.items.length} 个服务</button>`,
    ].join('');
    win.appendChild(el);
    const r = btn.getBoundingClientRect(), w = win.getBoundingClientRect();
    el.style.left = `${Math.max(8, Math.min(r.right - w.left - el.offsetWidth, w.width - el.offsetWidth - 8))}px`;
    el.style.top = `${r.bottom - w.top + 4}px`;
    btn.setAttribute('aria-expanded', 'true');
    el.querySelector('button:not([hidden])')?.focus();
  }
  function dialogTargets() {
    const d = state.dialog;
    if (!d) return [];
    if (d.kind === 'project') return allServices().filter((it) => it.p.id === d.key);
    if (d.kind === 'runtime') return allServices().filter((it) => (it.s.runtime || 'other') === d.key);
    return allServices().filter((it) => it.s.owner === 'orphan');
  }
  function closeDialog(refocus = true) {
    const d = state.dialog;
    state.dialog = null;
    $('#scrim')?.remove();
    if (refocus && d?.trigger) d.trigger.focus({ preventScroll: true });
  }
  function openDialog(kind, key, trigger) {
    closeMenu(false); closePopover(false);
    state.dialog = { kind, key, trigger };
    const list = dialogTargets();
    const name = kind === 'project' ? data.find((p) => p.id === key)?.name : kind === 'runtime' ? rt(key).name : '';
    const docker = list.filter(({ s }) => s.owner === 'docker').length;
    const verb = docker && docker === list.length ? '停止容器' : '停止';
    const title = kind === 'orphan' ? '清理全部孤儿服务？' : `${verb} ${name} 的全部服务？`;
    const body = kind === 'orphan'
      ? '这些服务的启动者已经退出，它们仍在占用端口。只会结束服务自己的进程树，不会影响终端和 AI 会话。'
      : (docker ? '容器会被停止，不会被删除；其余服务只会结束自己的进程树，不会关闭终端或 AI 会话。' : '只会结束这些服务自己的进程树，不会关闭终端或 AI 会话。');
    const el = document.createElement('div');
    el.className = 'scrim'; el.id = 'scrim';
    el.innerHTML = `<div class="dialog" role="alertdialog" aria-modal="true" aria-labelledby="dlgTitle" aria-describedby="dlgBody"><h2 id="dlgTitle">${esc(title)}</h2><p id="dlgBody">${esc(body)}</p>
    <ul>${list.map(({ s }) => `<li><span class="logo-tile">${logo(rt(s.runtime).logo)}</span><span class="name">${esc(s.label)}</span><code>${esc(s.ports.map((x) => `:${x}`).join(' '))}</code></li>`).join('')}</ul>
    <div class="actions"><button type="button" class="btn" data-dialog-cancel>取消</button><button type="button" class="btn danger" data-dialog-confirm>${verb} ${list.length} 个服务</button></div></div>`;
    win.appendChild(el);
    $('[data-dialog-cancel]', el)?.focus();
  }

  /* ---------- 菜单栏快捷面板 ---------- */
  function renderPanel() {
    const c = counts();
    const list = allServices().filter(({ s, p }) => matches(s, p));
    const gs = groups(list);
    // 整块重画会丢掉搜索框的焦点和光标位置：之前在输入就接着输入
    const input = $('#panelSearch');
    const caret = input && document.activeElement === input ? input.selectionStart : null;
    panel.innerHTML = `
    <div class="panel-search"><div class="search">${icon('i-search')}<input id="panelSearch" type="search" autocomplete="off" spellcheck="false" aria-label="搜索项目、服务或端口" placeholder="搜索项目、服务或端口" value="${esc(state.query)}">${state.query ? `<button type="button" class="search-clear" data-clear-search aria-label="清除搜索" title="清除搜索">${icon('i-close')}</button>` : '<kbd>esc</kbd>'}</div></div>
    <div class="panel-list" id="panelList">${
      gs.length ? gs.map((g) => {
        const collapsed = state.collapsed.has(g.key);
        return `<section class="pgroup${collapsed ? ' collapsed' : ''}" data-group="${esc(g.key)}"><button type="button" class="pgroup-head" data-toggle="${esc(g.key)}" aria-expanded="${!collapsed}" title="${esc(g.kind === 'runtime' ? g.name : g.project.name)}">${icon('i-chev', 'icon chev')}${avatarFor(g)}<span class="name">${esc(g.kind === 'runtime' ? g.name : g.project.name)}</span><span class="count">${g.items.length}</span></button><div class="rows">${g.items.map((it) => rowHTML(it)).join('')}</div></section>`;
      }).join('')
      : c.all ? stateHTML('i-search', `没有找到与“${esc(state.query.trim())}”匹配的服务`, '可以按项目名、端口号或运行时搜索。', `<button type="button" class="btn" data-clear-search>清除搜索</button>`)
      : stateHTML('i-bird', '还没拾到羽毛', '启动一个本地站点后，它会像羽毛一样落到这里。', `<button type="button" class="btn primary" data-rescan>重新扫描</button>`)
    }</div>
    <div class="panel-foot"><span class="sum">${gs.length} 个分组 · ${c.all} 个服务</span><span class="spacer"></span>
      ${c.orphan ? `<button type="button" class="text-btn" data-clean>${icon('i-trash')}清理孤儿 ${c.orphan}</button>` : ''}
      <button type="button" class="icon-btn" data-refresh aria-label="重新扫描" title="重新扫描">${icon('i-refresh')}</button>
      <button type="button" class="text-btn" data-main>${icon('i-window')}主窗口</button>
      <button type="button" class="icon-btn" data-settings aria-label="设置" title="设置">${icon('i-sliders')}</button>
    </div>`;
    if (caret !== null) { const again = $('#panelSearch'); again.focus({ preventScroll: true }); again.setSelectionRange(caret, caret); }
  }

  /* ---------- 动作 ---------- */
  let toastTimer = null;
  function toast(html) {
    const region = $('#toastRegion');
    region.innerHTML = `<div class="toast">${html}</div>`;
    const t = region.firstElementChild;
    const arm = () => { clearTimeout(toastTimer); toastTimer = setTimeout(() => t.remove(), 2800); };
    arm();
    for (const ev of ['mouseenter', 'focusin']) t.addEventListener(ev, () => clearTimeout(toastTimer));
    for (const ev of ['mouseleave', 'focusout']) t.addEventListener(ev, arm);
  }
  const fail = (what) => (e) => toast(`${icon('i-alert')}${what}失败：${esc(e?.message || String(e))}`);
  async function copyURL(s) {
    const url = urlOf(s);
    let ok = true;
    try { await bridge.copy(url); } catch (_) { ok = false; }
    toast(ok ? `${icon('i-check')}已复制 <code>${url}</code>` : `${icon('i-alert')}复制失败，地址是 <code>${url}</code>`);
  }
  async function stopServices(ids, done) {
    for (const id of ids) pendingStops.add(id);
    closePopover(false); closeMenu(false);
    rebuild(); // 让这一行马上变成“停止中”，不等下一份快照
    renderAll();
    const all = ids.flatMap((id) => { const it = find(id); return it ? it.s.ids : [id]; });
    try {
      const r = await bridge.stopServices(all);
      const text = r.failed ? `已停止 ${r.stopped} 个，${r.failed} 个没能停止` : `已停止 ${r.stopped} 个服务`;
      toast(`${icon(r.failed ? 'i-alert' : 'i-check')}${text}${r.message ? ` · ${esc(r.message)}` : ''}`);
    } catch (e) { fail('停止')(e); }
    for (const id of ids) pendingStops.delete(id);
    rebuild();
    if (done) done();
    renderAll();
  }
  async function rescan() {
    const btn = $('#refresh') || $('[data-refresh]');
    if (btn) { btn.classList.remove('is-spinning'); void btn.offsetWidth; btn.classList.add('is-spinning'); }
    if (state.view === 'error' || state.view === 'loading') { state.view = 'loading'; renderAll(); }
    try { applySnapshot(await bridge.rescan()); toast(`${icon('i-check')}已重新扫描 · ${counts().all} 个服务`); } catch (e) { fail('重新扫描')(e); }
  }

  /* ---------- 汇总渲染 ---------- */
  function renderAll() {
    renderSidebar(); renderToolbar(); renderMain();
    if (inPanel) renderPanel();
  }
  const setTheme = (t) => { state.theme = t; root.dataset.theme = t; };

  // 运行时长、启动时间会随时间变化：每 30 秒只更新这些文字，不重建列表
  function refreshTimes() {
    if (!raw) return;
    for (const p of raw.projects) {
      const pv = data.find((x) => x.id === p.id);
      if (!pv) continue;
      for (const s of p.services) {
        const sv = pv.services.find((x) => x.id === s.ids[0]);
        if (sv) Object.assign(sv, presentService(s, new Date()));
      }
    }
    if (state.popover) { if (inPanel) renderPanel(); renderPopover(); }
    if (inPanel) { renderPanel(); return; }
    for (const row of main.querySelectorAll('.row[data-service]')) {
      const it = find(row.dataset.service);
      if (!it) continue;
      const sub = $('.row-sub', row);
      if (sub) { const text = state.groupBy === 'runtime' ? it.p.name : `${it.s.owner === 'ai' ? 'AI 会话' : OWNER[it.s.owner]} · ${it.s.uptime || '刚刚启动'}`; sub.textContent = text; sub.title = text; }
      const side = $('.status', row);
      if (side && side.classList.contains('starting')) { const text = `启动中 ${it.s.uptime}`; $('.label', side).textContent = text; side.setAttribute('aria-label', text); }
    }
  }
  setInterval(refreshTimes, 30000);

  /* ---------- 事件 ---------- */
  document.addEventListener('click', (e) => {
    const btn = e.target.closest('button');
    if (!btn) { if (!e.target.closest('.popover, .menu, .dialog, .pgroup-head, .toast-region')) { closeMenu(false); if (state.popover) closePopover(false); } return; }
    const d = btn.dataset;
    if (d.dialogCancel !== undefined) { closeDialog(); return; }
    if (d.dialogConfirm !== undefined) {
      const ids = dialogTargets().map((it) => it.s.id);
      closeDialog(false);
      stopServices(ids);
      return;
    }
    if (btn.closest('.dialog')) return;
    if (d.popClose !== undefined) { closePopover(); return; }
    if (d.open) { const it = find(d.open); if (it) bridge.openURL(urlOf(it.s)).catch(fail('打开')); return; }
    if (d.copy) { const it = find(d.copy); if (it) copyURL(it.s); return; }
    if (d.detail !== undefined) { togglePopover(d.detail); return; }
    if (d.stop !== undefined) { const it = find(d.stop); if (it) stopServices([it.s.id]); return; }
    if (d.stopGroup !== undefined) { openDialog(groups().find((x) => x.key === d.stopGroup)?.kind === 'runtime' ? 'runtime' : 'project', d.stopGroup, btn); return; }
    if (d.clean !== undefined) { openDialog('orphan', null, btn); return; }
    if (d.menu === 'group') { if (state.menu === d.key) closeMenu(); else { state.menu = d.key; renderMenu(); } return; }
    if (d.toggle !== undefined) {
      const key = d.toggle;
      if (state.collapsed.has(key)) state.collapsed.delete(key); else state.collapsed.add(key);
      persist();
      closeMenu(false);
      if (inPanel) renderPanel(); else renderMain();
      const again = (inPanel ? panel : win).querySelector(`[data-toggle="${CSS.escape(key)}"]`);
      again?.focus({ preventScroll: true });
      return;
    }
    if (d.filter !== undefined) { state.filter = d.filter; state.project = null; renderAll(); return; }
    if (d.project !== undefined) { state.project = d.project; state.filter = 'all'; state.groupBy = 'project'; persist(); renderAll(); return; }
    if (d.group !== undefined) { state.groupBy = d.group; closePopover(false); persist(); renderAll(); return; }
    if (d.rt !== undefined) {
      // 从概览格跳到某个运行时：切到“按运行时”分组，展开它并定位过去
      state.groupBy = 'runtime'; state.collapsed.delete(d.rt); persist(); closePopover(false); closeMenu(false); renderAll();
      const tile = main.querySelector(`.card[data-group="${CSS.escape(d.rt)}"]`);
      if (tile) { tile.classList.add('is-flash'); tile.scrollIntoView({ block: 'nearest', behavior: 'smooth' }); setTimeout(() => tile.classList.remove('is-flash'), 1600); }
      return;
    }
    if (d.rescan !== undefined || d.refresh !== undefined || btn.id === 'refresh') { rescan(); return; }
    if (d.clearSearch !== undefined) { state.query = ''; renderAll(); (inPanel ? $('#panelSearch') : $('#search'))?.focus(); return; }
    if (d.main !== undefined) { bridge.showMain().catch(fail('打开主窗口')); return; }
    if (d.finder !== undefined) { const it = find(d.finder); closePopover(false); if (it) bridge.reveal(it.s.ids[0]).catch(fail('打开')); return; }
    if (d.finderGroup !== undefined) { closeMenu(false); bridge.revealProject(d.finderGroup).catch(fail('打开')); return; }
    if (d.setPrimary !== undefined) {
      const it = find(d.setPrimary); if (!it) return;
      bridge.setPrimary(it.s.ids[0]).then(() => { renderMain(); renderPopover(); toast(`${icon('i-check')}已把 ${esc(it.s.label)} 设为主入口`); }).catch(fail('设置'));
      return;
    }
    if (d.ignore !== undefined) { const it = find(d.ignore); closePopover(false); if (it) bridge.ignore(it.s.ids[0]).then(() => toast(`${icon('i-ignore')}已忽略 ${esc(it.s.label)}，可以在设置里恢复`)).catch(fail('忽略')); return; }
    if (d.ignoreGroup !== undefined) {
      const g = groups().find((x) => x.key === d.ignoreGroup); closeMenu(false); if (!g) return;
      bridge.ignoreGroup(g.key).then(() => toast(`${icon('i-ignore')}已忽略 ${esc(g.name)}，可以在设置里恢复`)).catch(fail('忽略'));
      return;
    }
    if (d.settings !== undefined || d.action === 'settings') { bridge.openSettings().catch(fail('打开设置')); return; }
  });
  document.addEventListener('input', (e) => {
    if (e.target.id !== 'search' && e.target.id !== 'panelSearch') return;
    state.query = e.target.value;
    if (inPanel) renderPanel(); else renderMain();
    renderToolbar();
  });
  main?.addEventListener('scroll', () => { closeMenu(false); if (state.popover) closePopover(false); });
  $('#panelList')?.addEventListener('scroll', () => { if (state.popover) closePopover(false); });
  document.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') { e.preventDefault(); (inPanel ? $('#panelSearch') : $('#search'))?.focus(); return; }
    if ((e.metaKey || e.ctrlKey) && e.key === ',') { e.preventDefault(); bridge.openSettings().catch(fail('打开设置')); return; }
    if (state.dialog && e.key === 'Tab') {
      const f = [...$('#scrim').querySelectorAll('button')];
      const i = f.indexOf(document.activeElement);
      e.preventDefault(); f[(i + (e.shiftKey ? f.length - 1 : 1)) % f.length].focus(); return;
    }
    if (e.key === 'Escape') {
      if (state.dialog) { closeDialog(); return; }
      if (state.menu) { closeMenu(); return; }
      if (state.popover) { closePopover(); return; }
      if (state.query) { state.query = ''; renderAll(); return; }
      if (state.project) { state.project = null; renderAll(); return; }
      if (inPanel) bridge.hidePanel();
      return;
    }
    if (inPanel && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      const rows = [...panel.querySelectorAll('.row-open')];
      if (!rows.length) return;
      e.preventDefault();
      const i = rows.indexOf(document.activeElement);
      rows[e.key === 'ArrowDown' ? (i + 1) % rows.length : (i - 1 + rows.length) % rows.length].focus();
    }
  });

  renderAll();
  bridge.snapshot().then(applySnapshot).catch((e) => { state.view = 'error'; state.scanMessage = String(e?.message || e); bridge.log?.(`snapshot 失败：${state.scanMessage}`); renderAll(); });
  bridge.onSnapshot(applySnapshot);
  // 窗口重新显示时如果还一份快照都没拿到（页面加载时监控还没完成第一次扫描），再补拉一次
  document.addEventListener('visibilitychange', () => { if (!document.hidden && !raw) bridge.snapshot().then(applySnapshot).catch(() => {}); });
  return { setTheme, setHotkey(label) { hotkeyLabel = label; renderSidebar(); }, snapshot: applySnapshot };
}
