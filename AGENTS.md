# AGENTS.md — Ploomi

Ploomi 是一个 macOS 菜单栏 + 桌面主窗口应用：扫描本机监听端口，认出每个服务属于哪个项目、用什么运行时，按项目/运行时分组显示，并可一键打开、复制地址、停止。Go 1.26 + Wails v3.1.0 + TypeScript/Vite 前端。**仓库根目录就是 Go 模块（`module ploomi`）和 Wails 工程根**；仓库只跟踪程序与构建配置，本地设计文档（`DESIGN.md`、`docs/`）被 `.gitignore` 排除；旧 Swift 实现已删除，不要恢复。

## 结构

```
main.go          入口：三个窗口（主窗口 `/`、快捷面板 `/?screen=panel`、设置 `/?screen=settings`）、托盘、应用菜单、日志
service.go       绑给前端的 `main.Ploomi.*` 方法（快照、停止、动作、设置、快捷键）
scan.go          `Ploomi scan [-json] [-no-probe]` 诊断命令（不开窗口扫描一次）
util.go          JSON 原子写入
internal/core/   扫描、进程、HTTP 探测、规则、分类、Docker、配置、停止（不依赖 Wails，可单测）
internal/present/ 视图模型：合并同一进程/同一容器的端口，Docker/未归类分组，排序
frontend/        TypeScript + Vite（src/ui.js 主界面、settings.ts、present.ts、wails.ts、mock.ts、shell.ts、styles/）
assets/          trayicon.png（菜单栏模板图标，小鸟剪影）、brand/（appicon.svg / trayicon.svg 图标源）、screenshots/（README 截图）
build/           Wails 打包配置：config.yml、Info.plist、图标、各平台 Taskfile
docs/            PRD.md、TECH-DESIGN.md、原型/（设计原型 HTML）——docs/ 与 DESIGN.md 已 gitignore，不进版本库
DESIGN.md        界面视觉规范（雾蓝软玻璃），改 UI 前必读
bin/             构建产物（`bin/Ploomi.app`）
```

## 常用命令

```bash
go test ./...                       # core + present 测试（internal/core 可用 -race）
go vet ./...
cd frontend && npm run typecheck    # tsc --noEmit
cd frontend && npm run build        # 产出 frontend/dist（被 Go embed）
wails3 package                      # 重编前端 + go build + 组装签名 → bin/Ploomi.app
wails3 dev                          # 开发模式
```

前端可脱离 Wails 用演示数据预览：`?mock=1`（加 `&screen=panel|settings`、`&theme=light|dark`、`&empty=1`、`&scan=error`），默认地址 `http://127.0.0.1:9245/`。

**本机环境注意**（macOS 开发机）：如果 shell 里 `node`/`npm`/`npx` 是坏掉的 nvm zsh 懒加载 shim，就用绝对路径的 node（`~/.nvm/versions/node/<版本>/bin/node`），并走 `node node_modules/typescript/bin/tsc`、`node node_modules/vite/bin/vite.js build`；`wails3` 的 Taskfile 会调用 `npm`，打包前把包装 `node .../npm/bin/npm-cli.js "$@"` 的脚本放到 `PATH` 前面（或设 `PACKAGE_MANAGER`）。`screencapture` 可能没有屏幕录制权限；若 `sample` 被 pyenv shim 占用，用 `/usr/bin/sample`。

## 架构边界（改代码前看）

- **core 不依赖 Wails 和 present**：它是纯 Go（`process_darwin.go` 用 cgo 调 `proc_pidinfo`/`proc_pidpath`/`syscall`）。输出 `core.Snapshot` 是只读快照，调用方拿到的是 clone，不要依赖改它。
- **present 只整理和排序**（合并行、分组、标签/URL/时间格式），不做业务判定。服务 id 来自 `core.ServiceID.String()`（`pid-port-秒.微秒`），`present.ParseID` 负责还原。
- **main 包负责 Wails 接线**：绑定名用 Go 包路径，所以是 `main.Ploomi.*`（前端 `frontend/src/wails.ts` 先试 `main.Ploomi.`，失败才退回 `ploomi.Ploomi.`）。数据流：Monitor 扫描 → `publish()` 发 `snapshot` 事件 → `ui.js` 重画；界面动作经 `Bridge` 接口（`model.ts`）→ `WailsBridge`（真实）或 `MockBridge`（浏览器预览）。
- **前端组件遵循 DESIGN.md**：token 在 `styles/tokens.css`（DESIGN.md §14 原样），`styles/app.css` 顶部把老变量名（`--surface`、`--fg`、`--accent` 等）桥接到 token；不要硬编码颜色/圆角/阴影，优先用变量。图标是 `src/assets/sprite.ts` 里的内联 SVG。
- **注释用中文，写“为什么”**；错误文案是中文并会直接显示给用户。新逻辑放 `internal/core` 或 `internal/present` 并配测试（fake 在 `internal/core/fakes_test.go`，风格见 `monitor_test.go`）。

## 必须记住的坑

- **菜单栏面板**：必须保持 NSPanel（`Mac.WindowClass: MacWindowClassPanel` + `PanelPreferences{NonActivating: true, FloatingPanel: true}`），`HideOnFocusLost` 自动收起；不要在 `togglePanel` 里 `app.Show()`/激活应用，否则从别的应用按 ⌥Space 会失焦自隐藏。快捷键回调按住时会连发，已有 300ms 去重；`SaveSettings` 只在热键真的变化时才 `GlobalShortcut.Register`（重复注册会报错）。
- **Go nil slice 会变 JSON `null`**：前端期望数组的地方别返回 nil（`core.Config.clone()` 用 `slices.Clone` 保留非 nil 空列表，前端也 `?? []` 兜底）。
- **容器**：用 `docker ps -q` + `docker inspect` 按发布的主机端口认领监听端口（OrbStack、Docker Desktop 通用）；监听者是运行时 helper 进程，**绝不能给 helper 发信号**，停止容器走 `docker stop`（`core.DockerContainerStopper`）。
- **配置兼容**：`~/Library/Application Support/Ploomi/config.json` 沿用早期 Swift 版格式（可选键 `ignoredContainers` 为空时不写出）；`prefs.json` 存 appearance/hotkey；日志 `~/Library/Logs/Ploomi/ploomi.log`（前端未捕获错误经 `FrontendLog` 绑定写入）。
- **Wails 日志**：`Wails Logger` 设成 Warn 以免每个资源请求刷日志；自己用 `slog` 默认 logger（写入 stderr + 文件）。
- **验证实机应用时**：不要在应用刚 `open` 启动、页面还在加载时用 System Events 的 `entire contents of window` 查可访问性树——会触发 WebKit `initializeAccessibility` 死循环，页面永远停在「正在读取端口列表…」。等几秒再用；优先看日志和 `Ploomi scan`。面板是失焦自动隐藏的，打开+检查要在同一个 osascript 里做。
- **品牌**：Ploomi 的隐喻是「小鸟收集羽毛，每个项目是一根羽毛」。`i-mark`（小鸟剪影，侧边栏）、`i-bird`（空状态）、`i-feather`（项目头像）是品牌图标，来自 Phosphor；`build/appicon.png` 由 `assets/brand/appicon.svg` 渲染（Chrome headless），改了要跑 `wails3 generate icons -input build/appicon.png -macfilename build/darwin/icons.icns -windowsfilename build/windows/icon.ico`。
- `frontend/dist` 与 `bin/` 是构建产物（已 gitignore），但 `frontend/dist` 会被 `//go:embed all:frontend/dist` 编进二进制，改前端后必须重新 `npm run build` / `wails3 package`。
- 修改 `build/config.yml` 的 `info` 后要跑 `wails3 task common:update:build-assets` 更新 Info.plist/图标。

## 文档

- `DESIGN.md`：界面规范（视觉、组件、动效、token），改前端前读。
- `docs/PRD.md`：需求（v1 范围：只发现/归类/打开/停止/忽略，不做启动服务、日志、环境变量）。
- `DESIGN.md` 与 `docs/` 是本地设计文档，`.gitignore` 已排除（不要提交）；`README.md` 是 GitHub 风格，截图在 `assets/screenshots/`（由 `?mock=1` 浏览器预览生成）。
- `docs/TECH-DESIGN.md`：技术设计；主体是早期 Swift 方案的历史记录，Go 对照见**附录 C**。
- `README.md`：构建、预览参数、目录说明。
