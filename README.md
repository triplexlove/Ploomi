<div align="center">

<img src="build/appicon.png" width="128" alt="Ploomi 图标" />

# Ploomi

**本地开发服务的统一入口** —— 自动发现本机正在运行的网站与服务，按项目分组成便当盒网格，
在菜单栏快捷面板和桌面主窗口里一键打开、停止。

收集本地开发的每一根羽毛 —— 每个项目，都是 Ploomi 拾到的一根羽毛。

[![macOS](https://img.shields.io/badge/macOS-14%2B-000000?logo=apple&logoColor=white)](#)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Wails](https://img.shields.io/badge/Wails-v3.1-DF0000)](https://v3.wails.io)
[![TypeScript](https://img.shields.io/badge/TypeScript-5-3178C6?logo=typescript&logoColor=white)](https://www.typescriptlang.org)
[![Status](https://img.shields.io/badge/status-v1-22C55E)](#)
[![License](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/triplexlove/Ploomi)](https://github.com/triplexlove/Ploomi/releases/latest)

</div>

---

## 📦 下载安装

到 [**Releases**](https://github.com/triplexlove/Ploomi/releases/latest) 下载最新版本（macOS 14+，Apple Silicon）：

| 文件 | 用法 |
| --- | --- |
| `Ploomi-0.2.0-macOS-arm64.dmg` | 打开镜像，把 **Ploomi** 拖进 `Applications` |
| `Ploomi-0.2.0-macOS-arm64.zip` | 解压后把 `Ploomi.app` 拖进「应用程序」或 `~/Applications` |

> 应用为 ad-hoc 本地签名（未做 Apple 公证）。首次打开若提示「无法验证开发者」：在 Finder 里**右键点 Ploomi → 打开**，或执行：
>
> ```bash
> xattr -dr com.apple.quarantine /Applications/Ploomi.app
> ```

## 📸 截图

| 主窗口 · 浅色 | 主窗口 · 深色 |
| :---: | :---: |
| ![主窗口 浅色](assets/screenshots/main-light.png) | ![主窗口 深色](assets/screenshots/main-dark.png) |
| **菜单栏快捷面板（⌥Space）** | **设置** |
| ![面板](assets/screenshots/panel-light.png) | ![设置](assets/screenshots/settings-light.png) |

> 截图为浏览器演示数据（`?mock=1`）。

## ✨ 功能

- 🧭 **自动发现**：调用系统 `/usr/sbin/lsof` 获取 TCP 监听端口，用 `proc_*` 原生接口读进程的工作目录、父进程、启动时间和参数，再对每个服务做一次 HTTP 探测。
- 🧱 **便当盒总览**：主窗口侧边栏列出运行中 / 启动中 / 异常 / 孤儿视图和各项目；右侧每张卡片是一个项目，服务行上有运行时 Logo、端口、归属和状态。可按项目或按运行时分组、搜索、只看某个项目。
- 🎛️ **菜单栏快捷面板**：⌥Space 随时弹出无边框毛玻璃面板，可直接打字搜索；`↑` `↓` 移动、`Esc` 收起、点到别处或切应用自动收起。
- 🐳 **Docker 容器**：通过 `docker ps` / `docker inspect` 识别容器发布的端口并归到「Docker」分组（OrbStack、Docker Desktop 都可以）；停止时执行 `docker stop`，不会误杀 OrbStack / Docker 的 helper 进程。
- 🏷️ **运行时识别**：Node、Go、Java、Python、Docker 各有 Logo；编译出来的 Go 二进制（如 `gosrv`）按 Go build info 认作 Go；归属分为 AI 会话 / 终端 / 孤儿 / 后台进程。
- 🛡️ **安全停止**：停止前校验 uid 与启动时间（防 PID 复用），只结束服务自己的进程树（SIGTERM → 5 秒 → SIGKILL），不碰终端、shell 或 AI 会话。
- ⚙️ **设置**：外观（跟随系统 / 浅色 / 深色）、开机启动、快捷键录制、已忽略列表恢复、AI 代理进程名。
- 🧰 **诊断命令**：`Ploomi scan` 不开窗口直接扫描一次并打印结果，方便排查识别问题。

## 🚀 快速开始

### 环境要求

- macOS 14 及以上（在 macOS 27.2 arm64 上实测）
- Go ≥ 1.26
- Node.js 20+ 与 npm
- Wails v3 CLI（v3.1.0）：`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`

### 构建与安装

```bash
# 在仓库根目录执行：重编前端 + 编译 Go + 组装并签名 .app
wails3 package

# 安装到用户应用目录（可选）
cp -R bin/Ploomi.app ~/Applications/
open ~/Applications/Ploomi.app
```

也可以把 `bin/Ploomi.app` 拖进「应用程序」。启动后菜单栏出现 Ploomi 图标，不占 Dock。

> `wails3 build` 只产出可执行文件 `bin/Ploomi`；`wails3 package` 才会组装 `bin/Ploomi.app`。

## 🕹️ 使用

| 操作 / 快捷键 | 作用 |
| --- | --- |
| **⌥ Space** | 打开 / 收起菜单栏快捷面板（可在设置里改） |
| 菜单栏图标左键 / 右键 | 弹出面板 / 打开菜单（打开主窗口、设置、退出） |
| ⌘ ⇧ P | 打开主窗口 |
| ⌘ , | 打开设置 |
| ⌘ F | 主窗口聚焦搜索框 |
| ⌘ 1 / ⌘ 2 | 主窗口 / 快捷面板 |
| ↑ / ↓ | 面板内在服务间移动 |
| Esc | 关闭浮层、对话框、清除搜索或收起面板 |

常用动作：点服务行在浏览器打开；复制地址；停止单个服务（立即执行）或整组停止（需确认）；详情浮层里可设为主入口、忽略、在 Finder 中显示；孤儿视图里可一键清理。

## 🧠 识别与分组

| 步骤 | 说明 |
| --- | --- |
| 扫描端口 | `/usr/sbin/lsof -iTCP -sTCP:LISTEN -P -n -Fpn`，约 50 ms |
| 进程信息 | `proc_pidinfo` / `proc_pidpath` / `sysctl`：工作目录、父进程、启动时间、参数 |
| 过滤 | 排除系统/应用包进程（`/Applications/`、`.app/Contents/`、`code_sign_clone` 等）、数据库等非 Web 进程、已在忽略列表里的服务和项目 |
| 项目归类 | git 根 → 最近的标记文件目录（`package.json`、`go.mod`、`pyproject.toml`、`compose.yaml` 等）→ 工作目录本身（临时项目）；家目录、`/`、`/tmp` 等永不作为项目根 |
| 归属 | 父进程是 launchd → 孤儿；祖先进程匹配 AI 代理名 → AI 会话；带控制终端 → 终端；其余 → 后台进程 |
| 运行时 / 标签 | 可执行文件名、命令行、响应特征、依赖推断框架（`相对目录 · Vite` 等）；编译的 Go 程序按 build info 识别 |
| 状态 | HTTP 探测（1.5 秒超时）：2xx/4xx 为运行中，5xx 为异常，无响应为异常并显示短原因；从未响应过的服务启动中，20 秒后隐藏并低频探测 |

## ⚙️ 配置与数据

| 路径 | 内容 |
| --- | --- |
| `~/Library/Application Support/Ploomi/config.json` | 忽略项、主入口覆盖、最近打开时间、AI 代理进程名；原子写入，损坏时备份为 `config.json.bak-<时间>` 并重建 |
| `~/Library/Application Support/Ploomi/prefs.json` | 界面偏好：外观（auto / light / dark）、快捷键 |
| `~/Library/Logs/Ploomi/ploomi.log` | 运行日志（Go 日志和前端未捕获错误） |

## 🛠️ 开发

```bash
go test ./...                 # 核心与展示层测试（internal/core 可加 -race）
go vet ./...

cd frontend
npm run typecheck             # tsc --noEmit
npm run build                 # 产出 frontend/dist（会被 Go embed 进二进制）
npm run dev                   # 浏览器预览：http://127.0.0.1:9245/?mock=1
```

前端预览可脱离 Wails 使用演示数据，通过 URL 参数切换状态：

```
?mock=1                       演示数据
&screen=panel | settings      快捷面板 / 设置
&theme=light | dark           强制浅色 / 深色
&empty=1                      空状态
&scan=error                   读取失败
```

不启动图形界面直接扫描（排查识别问题）：

```bash
bin/Ploomi.app/Contents/MacOS/Ploomi scan           # 表格
bin/Ploomi.app/Contents/MacOS/Ploomi scan -json     # 视图模型 JSON
bin/Ploomi.app/Contents/MacOS/Ploomi scan -no-probe # 不等 HTTP 探测
```

## 📁 项目结构

```
.
├── main.go              入口：主窗口 / 快捷面板 / 设置三个窗口、托盘、应用菜单、日志
├── service.go           前端可调用的方法（Wails 绑定 main.Ploomi.*）
├── scan.go              `Ploomi scan` 诊断命令
├── util.go              JSON 原子写入等小工具
├── internal/
│   ├── core/            扫描、进程、HTTP 探测、规则、Docker、配置、停止（不依赖 Wails）
│   └── present/         视图模型：合并同进程/同容器的端口，分组排序
├── frontend/            TypeScript + Vite 前端（src/ui.js、settings.ts、wails.ts、styles/…）
├── assets/              菜单栏模板图标与 README 截图
├── build/               Wails 打包配置（config.yml、图标、Info.plist）
└── Taskfile.yml         wails3 任务入口
```

## ⚠️ 已知限制

- 不负责启动服务（v1.1 计划），不显示日志与环境变量（v1.2）。
- 只显示实际监听的端口，不解析配置文件里的端口。
- 容器只识别 `docker ps/inspect` 能拿到的发布端口；原生数据库、Redis 进程不进主列表。
- 菜单栏图标左键弹出面板、右键出菜单，暂无运行中服务数量徽标。
- 应用为 ad-hoc 本地签名，未做 Apple 公证。
- 只在 macOS 27.2 arm64 上实测。

## 🪶 品牌

Ploomi 是一只收集羽毛的小鸟：每个本地项目都是它拾到的一根羽毛（项目头像就是羽毛），App 图标、菜单栏图标和空状态里的小鸟都是它。图标源文件在 [`assets/brand/`](assets/brand/)。

## 📄 License

本项目基于 [MIT License](LICENSE) 开源。

## 📝 说明

- 界面规范与设计文档（`DESIGN.md`、`docs/`）为本地文档，已通过 `.gitignore` 排除，不随仓库提交。
