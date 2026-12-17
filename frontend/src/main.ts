import '@fontsource-variable/jetbrains-mono';
import './styles/tokens.css';
import './styles/app.css';
import { SPRITE } from './assets/sprite';
import { MAIN_SHELL, PANEL_SHELL } from './shell';
import { createBridge } from './bridge';
import { startUI } from './ui.js';
import { startSettings } from './settings';
import type { Settings } from './model';

const root = document.documentElement;
// ?screen=panel / settings 决定这个窗口画哪一屏；?theme= 只给浏览器预览用
const params = new URLSearchParams(location.search);
const screen = params.get('screen') === 'panel' ? 'panel' : params.get('screen') === 'settings' ? 'settings' : 'main';
root.dataset.screen = screen;
document.body.insertAdjacentHTML('afterbegin', SPRITE);
document.getElementById('app')!.innerHTML = screen === 'panel' ? PANEL_SHELL : MAIN_SHELL;

const bridge = createBridge();
const darkQuery = matchMedia('(prefers-color-scheme: dark)');

// 窗口里看不到控制台，没接住的错误写进 ~/Library/Logs/Ploomi/ploomi.log
window.addEventListener('error', (e) => bridge.log(`错误：${e.message}（${e.filename}:${e.lineno}:${e.colno}）`));
window.addEventListener('unhandledrejection', (e) => bridge.log(`未处理的失败：${e.reason?.message ?? String(e.reason)}`));

let appearance: Settings['appearance'] = params.get('theme') === 'dark' ? 'dark' : params.get('theme') === 'light' ? 'light' : 'auto';
let systemDark = darkQuery.matches;
let ui: { setTheme(theme: string): void; setHotkey(label: string): void } | null = null;

function applyTheme() {
  const dark = appearance === 'dark' || (appearance === 'auto' && systemDark);
  root.dataset.theme = dark ? 'dark' : 'light';
  ui?.setTheme(dark ? 'dark' : 'light');
}

function applySettings(s: Settings) {
  if (!params.get('theme')) appearance = s.appearance || 'auto';
  ui?.setHotkey(s.hotkeyLabel || '⌥Space');
  applyTheme();
}

darkQuery.addEventListener('change', (e) => { systemDark = e.matches; applyTheme(); });
bridge.onSystemTheme((dark) => { systemDark = dark; applyTheme(); });
bridge.onSettings(applySettings);

if (screen === 'settings') startSettings(bridge);
else ui = startUI(bridge, { screen });
bridge.settings().then(applySettings).catch((e) => console.error('读取设置失败', e));
