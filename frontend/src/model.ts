/* Go 端（internal/present）整理好的视图模型：界面只负责把它画出来。 */

export type Status = 'running' | 'starting' | 'error';
export type Owner = 'ai' | 'terminal' | 'orphan' | 'background' | 'docker';
export type ProjectKind = 'project' | 'docker' | 'unassigned';

export interface HTTPInfo {
  probed: boolean;
  status: number;
  contentType: string;
  latencyMs: number;
  html: boolean;
}

export interface ContainerVM {
  id: string;
  name: string;
  image: string;
  composeProject: string;
  /** 端口映射，如「5432 → 5432、9001 → 9001」 */
  mapping: string;
}

export interface ServiceVM {
  /** 这一行包含的全部服务 id（同一进程的多个端口合并成一行）；第一个用来打开、设主入口 */
  ids: string[];
  label: string;
  /** node / go / java / python / docker / bun … 认不出时为空 */
  runtime: string;
  ports: number[];
  status: Status;
  /** 异常摘要，如「502」 */
  error: string;
  owner: Owner;
  agent: string;
  pid: number;
  exe: string;
  cmd: string;
  dir: string;
  startedAt: string;
  /** 主入口地址，如 http://localhost:5173 */
  url: string;
  http: HTTPInfo;
  primary: boolean;
  container?: ContainerVM;
}

export interface ProjectVM {
  id: string;
  name: string;
  /** 完整路径（title 用） */
  path: string;
  /** 显示用的路径，家目录缩写成 ~ */
  dir: string;
  kind: ProjectKind;
  temporary: boolean;
  services: ServiceVM[];
}

export interface SnapshotVM {
  projects: ProjectVM[];
  generatedAt: string;
  scan: { failed: boolean; message: string; since: string };
  stopping: string[];
}

export interface IgnoredVM {
  /** 恢复时传回给 Go */
  id: string;
  title: string;
  detail: string;
  /** service / project / container */
  kind: string;
  ignoredAt: string;
}

export interface Settings {
  appearance: 'auto' | 'light' | 'dark';
  launchAtLogin: boolean;
  /** Wails 加速键写法，如 Alt+Space */
  hotkey: string;
  /** 给人看的写法，如 ⌥Space */
  hotkeyLabel: string;
  aiAgentProcessNames: string[];
  ignored: IgnoredVM[];
}

export interface StopResult {
  stopped: number;
  failed: number;
  message: string;
}

/** 界面与 Go 之间的全部动作。真实实现走 Wails 绑定，浏览器预览用 mock。 */
export interface Bridge {
  snapshot(): Promise<SnapshotVM>;
  onSnapshot(fn: (s: SnapshotVM) => void): () => void;
  stopServices(ids: string[]): Promise<StopResult>;
  rescan(): Promise<SnapshotVM>;
  openURL(url: string): Promise<void>;
  copy(text: string): Promise<void>;
  reveal(id: string): Promise<void>;
  revealProject(key: string): Promise<void>;
  setPrimary(id: string): Promise<void>;
  ignore(id: string): Promise<void>;
  ignoreGroup(key: string): Promise<void>;
  openSettings(): Promise<void>;
  closeSettings(): Promise<void>;
  showMain(): Promise<void>;
  hidePanel(): Promise<void>;
  settings(): Promise<Settings>;
  saveSettings(s: Settings): Promise<Settings>;
  onSettings(fn: (s: Settings) => void): () => void;
  unignore(id: string): Promise<void>;
  /** 系统外观变化（深色 / 浅色） */
  onSystemTheme(fn: (dark: boolean) => void): () => void;
  /** 把前端没接住的错误写进 Go 的日志（窗口没有开发者工具时靠它排查） */
  log(message: string): void;
}
