/* 把 Go 给的视图模型整理成界面直接显示的样子：只做显示文案的拼装（时间、响应、进程名），不含业务判断。 */
import type { ProjectVM, ServiceVM, SnapshotVM, Status } from './model';

export interface ServiceView {
  id: string;
  ids: string[];
  label: string;
  runtime: string;
  ports: number[];
  status: Status;
  error: string;
  owner: string;
  agent: string;
  proc: string;
  cmd: string;
  dir: string;
  mapping?: string;
  started: string;
  uptime: string;
  http: string;
  primary: boolean;
  url: string;
}

export interface ProjectView {
  id: string;
  name: string;
  path: string;
  dir: string;
  kind: string;
  temporary: boolean;
  services: ServiceView[];
}

const pad = (n: number) => String(n).padStart(2, '0');

export function formatDuration(ms: number): string {
  if (ms < 0) ms = 0;
  const s = Math.floor(ms / 1000);
  if (s < 60) return `${s} 秒`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} 分钟`;
  const h = Math.floor(m / 60);
  if (h < 24) return m % 60 ? `${h} 小时 ${m % 60} 分` : `${h} 小时`;
  const d = Math.floor(h / 24);
  return h % 24 ? `${d} 天 ${h % 24} 小时` : `${d} 天`;
}

function sameDay(a: Date, b: Date) {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

export function formatStarted(iso: string, now: Date): string {
  const d = new Date(iso);
  if (isNaN(d.getTime())) return '未知';
  const hm = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  if (sameDay(d, now)) return `今天 ${hm}`;
  const y = new Date(now);
  y.setDate(now.getDate() - 1);
  if (sameDay(d, y)) return `昨天 ${hm}`;
  return `${d.getMonth() + 1}月${d.getDate()}日 ${hm}`;
}

export function formatClock(iso: string): string {
  const d = new Date(iso);
  return isNaN(d.getTime()) ? '' : `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

const STATUS_TEXT: Record<number, string> = {
  200: 'OK', 201: 'Created', 204: 'No Content', 301: 'Moved', 302: 'Found', 304: 'Not Modified',
  400: 'Bad Request', 401: 'Unauthorized', 403: 'Forbidden', 404: 'Not Found', 405: 'Method Not Allowed',
  500: 'Server Error', 502: 'Bad Gateway', 503: 'Service Unavailable', 504: 'Gateway Timeout',
};

/** 响应一栏的说明；error 是状态旁的短标签（异常 502 / 异常 超时） */
export function describeHTTP(s: ServiceVM): { http: string; error: string } {
  const h = s.http;
  if (!h.probed) return { http: s.container ? '容器端口，没有 HTTP 响应' : '等待首次响应', error: '' };
  if (h.status > 0) {
    const type = (h.contentType || '').split(';')[0].trim();
    return { http: `${h.status} ${STATUS_TEXT[h.status] || ''} · ${type || '无类型'} · ${h.latencyMs} ms`.replace(/  +/g, ' '), error: h.status >= 400 ? String(h.status) : '' };
  }
  if (h.latencyMs < 0) return { http: '连接超时', error: '超时' };
  return { http: '连接被拒绝', error: '拒绝连接' };
}

export function presentService(s: ServiceVM, now: Date): ServiceView {
  const started = new Date(s.startedAt);
  const uptime = isNaN(started.getTime()) ? '' : formatDuration(now.getTime() - started.getTime());
  const { http } = describeHTTP(s);
  const isDocker = s.owner === 'docker';
  return {
    id: s.ids[0], ids: s.ids, label: s.label, runtime: s.runtime, ports: s.ports, status: s.status, error: s.error,
    owner: s.owner, agent: s.agent,
    proc: isDocker && s.container ? `容器 ${s.container.name} · ${s.container.image}` : `${s.exe || '进程'} · PID ${s.pid}`,
    cmd: s.cmd, dir: s.dir, mapping: s.container?.mapping,
    started: formatStarted(s.startedAt, now), uptime, http,
    primary: s.primary, url: s.url,
  };
}

export function present(snapshot: SnapshotVM, now = new Date()): ProjectView[] {
  return snapshot.projects
    .filter((p: ProjectVM) => p.services.length)
    .map((p: ProjectVM) => ({
      id: p.id, name: p.name, path: p.path, dir: p.dir, kind: p.kind, temporary: p.temporary,
      services: p.services.map((s: ServiceVM) => presentService(s, now)),
    }));
}
