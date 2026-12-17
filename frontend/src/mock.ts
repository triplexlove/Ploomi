/* 浏览器预览用的桥接：数据取自原型里的演示数据，动作只改内存。加 ?mock=1 可以脱离 Wails 打开页面。 */
import type { Bridge, ProjectVM, ServiceVM, Settings, SnapshotVM, StopResult } from './model';

const MIN = 60_000, HOUR = 3_600_000;

function svc(partial: Partial<ServiceVM> & Pick<ServiceVM, 'ids' | 'label' | 'runtime' | 'ports' | 'status' | 'owner' | 'exe' | 'dir' | 'startedAt'>): ServiceVM {
  const port = partial.ports[0];
  return {
    error: '', agent: '', pid: 0, cmd: '', url: `http://localhost:${port}`,
    http: { probed: true, status: 200, contentType: 'text/html', latencyMs: 20, html: true },
    primary: false, ...partial,
  };
}

export function demoSnapshot(now = new Date()): SnapshotVM {
  const ago = (ms: number) => new Date(now.getTime() - ms).toISOString();
  const web = (contentType: string) => ({ probed: true, status: 200, contentType, latencyMs: 18, html: contentType.includes('html') });
  const projects: ProjectVM[] = [
    { id: '/Users/dev/Desktop/develop/acme-web', name: 'acme-web', path: '/Users/dev/Desktop/develop/acme-web', dir: '~/Desktop/develop/acme-web', kind: 'project', temporary: false, services: [
      svc({ ids: ['aw-web'], label: 'web · Vite', runtime: 'node', ports: [5173], status: 'running', owner: 'ai', agent: 'zcode', pid: 4821, exe: 'node', cmd: 'npm run dev', dir: '~/Desktop/develop/acme-web/web', startedAt: ago(2 * HOUR + 21 * MIN), primary: true }),
      svc({ ids: ['aw-api'], label: 'server · Node', runtime: 'node', ports: [8787], status: 'running', owner: 'ai', agent: 'zcode', pid: 4930, exe: 'node', cmd: 'node server/http.mjs', dir: '~/Desktop/develop/acme-web/server', startedAt: ago(2 * HOUR + 21 * MIN), http: web('application/json') }),
    ] },
    { id: '/Users/dev/Desktop/develop/blog', name: 'blog', path: '/Users/dev/Desktop/develop/blog', dir: '~/Desktop/develop/blog', kind: 'project', temporary: false, services: [
      svc({ ids: ['blog-web'], label: 'Python', runtime: 'python', ports: [8765], status: 'running', owner: 'orphan', pid: 3318, exe: 'python', cmd: 'python app.py', dir: '~/Desktop/develop/blog', startedAt: ago(15 * HOUR), primary: true }),
    ] },
    { id: '/private/tmp/sandbox-site', name: 'sandbox-site', path: '/private/tmp/sandbox-site', dir: '/private/tmp/sandbox-site', kind: 'project', temporary: true, services: [
      svc({ ids: ['sb-web'], label: 'Astro', runtime: 'node', ports: [4180], status: 'running', owner: 'ai', agent: 'zcode', pid: 5120, exe: 'node', cmd: 'npx astro dev', dir: '/private/tmp/sandbox-site', startedAt: ago(23 * MIN), http: web('text/html') , primary: true }),
    ] },
    { id: '/private/tmp/go-spike/gosrv', name: 'gosrv', path: '/private/tmp/go-spike/gosrv', dir: '/private/tmp/go-spike/gosrv', kind: 'project', temporary: false, services: [
      svc({ ids: ['gs-web'], label: 'gosrv', runtime: 'go', ports: [1088], status: 'running', owner: 'orphan', pid: 2944, exe: 'gosrv', cmd: './gosrv', dir: '/private/tmp/go-spike/gosrv', startedAt: ago(17 * HOUR), primary: true }),
    ] },
    { id: '/Users/dev/Desktop/develop/storefront', name: 'storefront', path: '/Users/dev/Desktop/develop/storefront', dir: '~/Desktop/develop/storefront', kind: 'project', temporary: false, services: [
      svc({ ids: ['sf-web'], label: 'Next.js', runtime: 'node', ports: [3000], status: 'starting', owner: 'ai', agent: 'zcode', pid: 7302, exe: 'node', cmd: 'next dev', dir: '~/Desktop/develop/storefront', startedAt: ago(6_000), http: { probed: false, status: 0, contentType: '', latencyMs: 0, html: false }, primary: true }),
      svc({ ids: ['sf-admin'], label: 'admin · Vite', runtime: 'node', ports: [4000], status: 'error', error: '502', owner: 'terminal', pid: 7311, exe: 'node', cmd: 'npm run dev', dir: '~/Desktop/develop/storefront/admin', startedAt: ago(27 * MIN), http: { probed: true, status: 502, contentType: 'text/html', latencyMs: 1200, html: true } }),
    ] },
    { id: 'docker', name: 'Docker', path: '容器', dir: '', kind: 'docker', temporary: false, services: [
      svc({ ids: ['dk-db'], label: 'app-db', runtime: 'docker', ports: [5432], status: 'running', owner: 'docker', pid: 0, exe: '', cmd: 'postgres:16', dir: '', startedAt: ago(5 * HOUR), http: { probed: false, status: 0, contentType: '', latencyMs: 0, html: false }, primary: true, container: { id: 'c1', name: 'app-db', image: 'postgres:16', composeProject: 'acme', mapping: '容器 5432 → 主机 5432' } }),
      svc({ ids: ['dk-minio'], label: 'minio', runtime: 'docker', ports: [9000, 9001], status: 'running', owner: 'docker', pid: 0, exe: '', cmd: 'minio/minio', dir: '', startedAt: ago(5 * HOUR), http: { probed: false, status: 0, contentType: '', latencyMs: 0, html: false }, container: { id: 'c2', name: 'minio', image: 'minio/minio', composeProject: '', mapping: '容器 9000、9001 → 主机 9000、9001' } }),
    ] },
    { id: 'unassigned', name: '未归类', path: '认不出项目目录的服务', dir: '~', kind: 'unassigned', temporary: false, services: [
      svc({ ids: ['un-agent'], label: 'agent-cli', runtime: 'node', ports: [49374], status: 'running', owner: 'background', pid: 2207, exe: 'node', cmd: 'agent-cli', dir: '~', startedAt: ago(2 * HOUR + 55 * MIN), http: web('application/json') }),
    ] },
  ];
  return { projects, generatedAt: now.toISOString(), scan: { failed: false, message: '', since: '' }, stopping: [] };
}

export class MockBridge implements Bridge {
  private data = demoSnapshot();
  private listeners = new Set<(s: SnapshotVM) => void>();
  private themeListeners = new Set<(dark: boolean) => void>();
  private settingsListeners = new Set<(s: Settings) => void>();
  private settingsValue: Settings = { appearance: 'auto', launchAtLogin: false, hotkey: 'Alt+Space', hotkeyLabel: '⌥Space', aiAgentProcessNames: ['zcode-cli', 'opencode', 'claude', 'codex'], ignored: [] };

  constructor() {
    const params = new URLSearchParams(location.search);
    if (params.get('empty') === '1') this.data.projects = [];
    // 演示读取失败：保留数据，顶部出提示条
    if (params.get('scan') === 'error') this.data.scan = { failed: true, message: '/usr/sbin/lsof 没有返回结果（退出码 1）', since: new Date().toISOString() };
    this.slow = params.get('slow') === '1';
    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => this.themeListeners.forEach((fn) => fn(e.matches)));
    // 让“启动中”的计时动起来
    setInterval(() => { this.data.generatedAt = new Date().toISOString(); this.emit(); }, 30_000);
  }
  private emit() { const snap = structuredClone(this.data); this.listeners.forEach((fn) => fn(snap)); }
  private slow = false;
  async snapshot() {
    if (this.slow) await new Promise((r) => setTimeout(r, 2500));
    return structuredClone(this.data);
  }
  onSnapshot(fn: (s: SnapshotVM) => void) { this.listeners.add(fn); return () => this.listeners.delete(fn); }
  async stopServices(ids: string[]): Promise<StopResult> {
    await new Promise((r) => setTimeout(r, 700));
    let stopped = 0;
    for (const p of this.data.projects) {
      const keep = p.services.filter((s) => !s.ids.some((id) => ids.includes(id)));
      stopped += p.services.length - keep.length;
      p.services = keep;
      if (p.services.length && !p.services.some((s) => s.primary)) p.services[0].primary = true;
    }
    this.data.projects = this.data.projects.filter((p) => p.services.length);
    this.emit();
    return { stopped, failed: 0, message: '' };
  }
  async rescan() { this.emit(); return this.snapshot(); }
  async openURL(url: string) { window.open(url, '_blank', 'noopener'); }
  async copy(text: string) { await navigator.clipboard.writeText(text); }
  private drop(id: string) {
    for (const p of this.data.projects) {
      const s = p.services.find((x) => x.ids.includes(id));
      if (s) this.settingsValue.ignored.push({ id, title: s.label, detail: s.dir, kind: 'service', ignoredAt: new Date().toISOString() });
      p.services = p.services.filter((x) => !x.ids.includes(id));
      if (p.services.length && !p.services.some((x) => x.primary)) p.services[0].primary = true;
    }
    this.data.projects = this.data.projects.filter((p) => p.services.length);
  }
  async reveal() { /* 浏览器里没有 Finder */ }
  async revealProject() { /* 同上 */ }
  async setPrimary(id: string) {
    for (const p of this.data.projects) { const hit = p.services.find((s) => s.ids.includes(id)); if (hit) { p.services.forEach((s) => (s.primary = false)); hit.primary = true; } }
    this.emit();
  }
  async ignore(id: string) { this.drop(id); this.emit(); }
  async ignoreGroup(key: string) {
    const p = this.data.projects.find((x) => x.id === key);
    for (const s of p ? [...p.services] : []) this.drop(s.ids[0]);
    this.emit();
  }
  async openSettings() { /* 浏览器预览里直接切到设置页 */ location.href = '?mock=1&screen=settings'; }
  async closeSettings() { location.href = '?mock=1'; }
  async showMain() { location.href = '?mock=1'; }
  async hidePanel() { history.back(); }
  async settings() { return structuredClone(this.settingsValue); }
  async saveSettings(s: Settings) { this.settingsValue = structuredClone(s); this.settingsListeners.forEach((fn) => fn(structuredClone(s))); return this.settings(); }
  onSettings(fn: (s: Settings) => void) { this.settingsListeners.add(fn); return () => this.settingsListeners.delete(fn); }
  async unignore(id: string) { this.settingsValue.ignored = this.settingsValue.ignored.filter((x) => x.id !== id); }
  onSystemTheme(fn: (dark: boolean) => void) { this.themeListeners.add(fn); fn(matchMedia('(prefers-color-scheme: dark)').matches); return () => this.themeListeners.delete(fn); }
  log(message: string) { console.error('[ploomi]', message); }
}
