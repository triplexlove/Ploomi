/* 设置窗口：外观、开机启动、快捷键、已忽略的项目和服务、AI 代理进程名。 */
import type { Bridge, IgnoredVM, Settings } from './model';

const $ = (sel: string, root: ParentNode = document) => root.querySelector(sel);
const esc = (s: unknown) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c] as string));
const icon = (id: string) => `<svg class="icon" aria-hidden="true"><use href="#${id}"/></svg>`;

const MOD: Record<string, [string, string]> = { meta: ['Cmd', '⌘'], ctrl: ['Ctrl', '⌃'], alt: ['Alt', '⌥'], shift: ['Shift', '⇧'] };
const KEYS: Record<string, string> = { ' ': 'Space', ArrowUp: 'Up', ArrowDown: 'Down', ArrowLeft: 'Left', ArrowRight: 'Right', Escape: 'Esc', Enter: 'Enter', Tab: 'Tab', Backspace: 'Backspace', Delete: 'Delete', Home: 'Home', End: 'End', PageUp: 'PageUp', PageDown: 'PageDown' };

/** 把按下的一组键写成 Wails 加速键（Cmd+Alt+Space）和给人看的写法（⌘⌥Space）；只有修饰键时返回 null */
export function acceleratorOf(e: KeyboardEvent): { hotkey: string; hotkeyLabel: string } | null {
  const parts: string[] = [];
  const glyphs: string[] = [];
  for (const [prop, [name, glyph]] of Object.entries(MOD)) {
    if (e[prop as 'metaKey']) { parts.push(name); glyphs.push(glyph); }
  }
  const k = e.key;
  const key = KEYS[k] ?? (/^[a-z]$/i.test(k) ? k.toUpperCase() : /^F\d{1,2}$/.test(k) ? k : null);
  if (!key) return null;
  return { hotkey: [...parts, key].join('+'), hotkeyLabel: `${glyphs.join('')}${key}` };
}

export function startSettings(bridge: Bridge) {
  const app = $('#app') as HTMLElement;
  let s: Settings | null = null;
  let capturing = false;

  function render() {
    if (!s) return;
    const cur: Settings = s;
    const kindName: Record<string, string> = { service: '服务', project: '项目', container: '容器' };
    const ignoredList = s.ignored ?? [];
    const ignored = ignoredList.length
      ? ignoredList.map((x: IgnoredVM) => `<div class="set-row"><div class="txt"><b>${esc(x.title)}</b><span>${esc(x.detail || kindName[x.kind] || '')}</span></div><button type="button" class="btn" data-unignore="${esc(x.id)}">${icon('i-restore')}恢复</button></div>`).join('')
      : '<div class="set-empty">没有被忽略的服务或项目。</div>';
    app.innerHTML = `<div class="settings">
      <h1>设置</h1>
      <div class="side-label">通用</div>
      <div class="set-group">
        <div class="set-row"><div class="txt"><b>外观</b></div>
          <div class="seg" role="group" aria-label="外观" id="appearance">
            ${(['auto', 'light', 'dark'] as const).map((a) => `<button type="button" data-appearance="${a}" aria-pressed="${cur.appearance === a}">${{ auto: '跟随系统', light: '浅色', dark: '深色' }[a]}</button>`).join('')}
          </div></div>
        <div class="set-row"><div class="txt"><b>开机时启动</b><span>登录后在菜单栏待命</span></div><button type="button" class="set-switch" role="switch" aria-checked="${s.launchAtLogin}" aria-label="开机时启动" data-launch></button></div>
        <div class="set-row"><div class="txt"><b>快捷面板快捷键</b><span>在任何应用里按下都能打开</span></div><button type="button" class="btn" id="hotkey" aria-label="修改快捷键">${capturing ? '按下新的组合键…' : `<kbd>${esc(s!.hotkeyLabel)}</kbd>`}</button></div>
      </div>
      <div class="side-label">已忽略</div>
      <div class="set-group set-list">${ignored}</div>
      <div class="side-label">AI 代理</div>
      <div class="set-group">
        <div class="set-row"><div class="txt"><b>认作 AI 会话的进程名</b><span>这些进程启动的服务归为「AI 会话」，用逗号分开</span></div><input id="agents" type="text" spellcheck="false" value="${esc((s.aiAgentProcessNames ?? []).join(', '))}"></div>
      </div>
      <div class="foot"><span class="brand-note">${icon('i-bird')}收集本地开发的每一根羽毛</span><button type="button" class="btn primary" id="done">完成</button></div>
    </div>`;
  }

  async function save(patch: Partial<Settings>) {
    if (!s) return;
    try { s = await bridge.saveSettings({ ...s, ...patch }); } catch (e) { console.error(e); }
    render();
  }

  app.addEventListener('click', async (e) => {
    const btn = (e.target as Element).closest('button') as HTMLButtonElement | null;
    if (!btn) return;
    if (btn.dataset.appearance) { save({ appearance: btn.dataset.appearance as Settings['appearance'] }); return; }
    if ('launch' in btn.dataset) { save({ launchAtLogin: !s?.launchAtLogin }); return; }
    if (btn.dataset.unignore !== undefined) { await bridge.unignore(btn.dataset.unignore); s = await bridge.settings(); render(); return; }
    if (btn.id === 'hotkey') { capturing = true; render(); return; }
    if (btn.id === 'done') { bridge.closeSettings().catch(() => history.back()); return; }
  });
  app.addEventListener('keydown', (e) => {
    if (!capturing) return;
    e.preventDefault();
    if (e.key === 'Escape') { capturing = false; render(); return; }
    const acc = acceleratorOf(e);
    if (!acc) return;
    capturing = false;
    save(acc);
  });
  app.addEventListener('keydown', (e) => {
    const input = e.target as HTMLElement;
    if (input.id === 'agents' && e.key === 'Enter') input.blur();
  });
  app.addEventListener('focusout', (e) => {
    const input = e.target as HTMLInputElement;
    if (input.id === 'agents' && s) save({ aiAgentProcessNames: input.value.split(/[,，]/).map((x) => x.trim()).filter(Boolean) });
  });

  bridge.settings().then((v) => { s = v; render(); });
  bridge.onSettings((v) => { if (!capturing) { s = v; render(); } });
}
