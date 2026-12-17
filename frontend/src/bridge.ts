/* 选桥接：在 Wails 窗口里走 Go 绑定；其余情况（浏览器里直接打开、或带 ?mock=1）用演示数据。 */
import type { Bridge } from './model';
import { MockBridge } from './mock';
import { WailsBridge } from './wails';

export function createBridge(): Bridge {
  const mock = new URLSearchParams(location.search).has('mock');
  const inWails = !mock && Boolean((window as unknown as { _wails?: unknown })._wails);
  return inWails ? new WailsBridge() : new MockBridge();
}
