/* 真实实现：每个方法对应 Go 端 Ploomi 服务（service.go）的一个导出方法，数据由 Go 推送。 */
import { Call, Events } from '@wailsio/runtime';
import type { Bridge, Settings, SnapshotVM, StopResult } from './model';

// 绑定名的格式是「Go 包路径.服务名.方法名」。Ploomi 服务定义在 main 包里，所以运行时是 main.Ploomi.*；
// 万一以后挪进别的包（比如 ploomi 包），第一次调用失败后会自动换前缀重试并记住结果。
// 这里不依赖生成的 bindings 目录，类型在 model.ts 里。
const PREFIXES = ['main.Ploomi.', 'ploomi.Ploomi.'] as const;
let prefixIndex = 0;
const unknownMethod = (e: unknown) => /unknown bound method name/i.test(String((e as { message?: string } | null)?.message ?? e));
const call = <T>(name: string, args: unknown[]): Promise<T> => Call.ByName(PREFIXES[prefixIndex] + name, ...args) as Promise<T>;
const invoke = async <T>(name: string, ...args: unknown[]): Promise<T> => {
  try {
    return await call<T>(name, args);
  } catch (e) {
    if (prefixIndex + 1 < PREFIXES.length && unknownMethod(e)) {
      prefixIndex++;
      return await call<T>(name, args);
    }
    throw e;
  }
};

export class WailsBridge implements Bridge {
  snapshot() { return invoke<SnapshotVM>('Snapshot'); }
  onSnapshot(fn: (s: SnapshotVM) => void) {
    const off = Events.On('snapshot', (e) => fn(e.data as SnapshotVM));
    return () => off();
  }
  stopServices(ids: string[]) { return invoke<StopResult>('StopServices', ids); }
  rescan() { return invoke<SnapshotVM>('Rescan'); }
  openURL(url: string) { return invoke<void>('OpenURL', url); }
  copy(text: string) { return invoke<void>('CopyText', text); }
  reveal(id: string) { return invoke<void>('Reveal', id); }
  revealProject(key: string) { return invoke<void>('RevealProject', key); }
  setPrimary(id: string) { return invoke<void>('SetPrimary', id); }
  ignore(id: string) { return invoke<void>('Ignore', id); }
  ignoreGroup(key: string) { return invoke<void>('IgnoreGroup', key); }
  openSettings() { return invoke<void>('OpenSettings'); }
  closeSettings() { return invoke<void>('CloseSettings'); }
  showMain() { return invoke<void>('ShowMain'); }
  hidePanel() { return invoke<void>('HidePanel'); }
  settings() { return invoke<Settings>('GetSettings'); }
  saveSettings(s: Settings) { return invoke<Settings>('SaveSettings', s); }
  onSettings(fn: (s: Settings) => void) {
    const off = Events.On('settings', (e) => fn(e.data as Settings));
    return () => off();
  }
  unignore(id: string) { return invoke<void>('Unignore', id); }
  onSystemTheme(fn: (dark: boolean) => void) {
    const off = Events.On('systemTheme', (e) => fn(Boolean(e.data)));
    return () => off();
  }
  log(message: string) { void invoke<void>('FrontendLog', message).catch(() => {}); }
}
