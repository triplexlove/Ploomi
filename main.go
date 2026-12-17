// Ploomi：管理本地正在运行的开发服务的菜单栏应用。
// 三个窗口装同一份前端：主窗口（/）、菜单栏快捷面板（/?screen=panel）、设置（/?screen=settings）。
package main

import (
	"embed"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"ploomi/internal/present"
)

//go:embed all:frontend/dist
var assets embed.FS

// 菜单栏图标：黑色模板图，系统按菜单栏深浅自动着色
//
//go:embed assets/trayicon.png
var trayIcon []byte

func init() {
	// 给生成绑定和类型检查用的事件名；前端按名字监听
	application.RegisterEvent[present.Snapshot]("snapshot")
	application.RegisterEvent[Settings]("settings")
}

func main() {
	// `Ploomi scan`：不开窗口，扫描一次把结果打印出来（排查识别问题用）
	if len(os.Args) > 1 && os.Args[1] == "scan" {
		os.Exit(runScan(os.Args[2:], os.Stdout))
	}
	logger := newLogger(slog.LevelInfo)
	slog.SetDefault(logger)
	p := &Ploomi{}
	app := application.New(application.Options{
		Name:        "Ploomi",
		Description: "管理本地正在运行的开发服务",
		Services: []application.Service{
			application.NewService(p),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			// 只在菜单栏出现，不占 Dock
			ActivationPolicy: application.ActivationPolicyAccessory,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		// 已经在运行时再点一次图标：把主窗口调出来
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               "io.github.triplexlove.ploomi.desktop",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { _ = p.ShowMain() },
		},
		// Wails 自己的日志（每个资源请求都会记一条）只留警告以上；Ploomi 的日志走 slog，仍是 Info
		Logger: newLogger(slog.LevelWarn),
	})
	p.app = app
	p.setupWindows()
	p.setupTray()
	p.setupMenu()
	slog.Info("Ploomi 启动")
	if err := app.Run(); err != nil {
		slog.Error("退出", "err", err)
		os.Exit(1)
	}
}

// newLogger 把日志同时写到标准错误和 ~/Library/Logs/Ploomi/ploomi.log（用 open 启动时没有终端）
func newLogger(level slog.Level) *slog.Logger {
	writers := []io.Writer{os.Stderr}
	if dir := filepath.Join(homeDir(), "Library", "Logs", "Ploomi"); os.MkdirAll(dir, 0o755) == nil {
		path := filepath.Join(dir, "ploomi.log")
		if fi, err := os.Stat(path); err == nil && fi.Size() > 2<<20 {
			_ = os.Remove(path) // 超过 2 MB 就从头写
		}
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			writers = append(writers, f)
		}
	}
	return slog.New(slog.NewTextHandler(io.MultiWriter(writers...), &slog.HandlerOptions{Level: level}))
}

func (p *Ploomi) setupWindows() {
	// 主窗口：隐藏标题栏、保留红黄绿按钮，顶部工具栏自己当拖动区
	p.main = p.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                       "main",
		Title:                      "Ploomi",
		Width:                      1120,
		Height:                     720,
		MinWidth:                   760,
		MinHeight:                  480,
		URL:                        "/",
		BackgroundColour:           application.NewRGB(235, 241, 254),
		DefaultContextMenuDisabled: true,
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInset,
		},
	})
	// 关掉主窗口只是收起来，菜单栏里还在
	p.main.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		p.main.Hide()
		e.Cancel()
	})

	// 快捷面板：贴在菜单栏图标下面的无边框窗口，点到别处自动收起
	p.panel = p.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                       "panel",
		Width:                      400,
		Height:                     540,
		URL:                        "/?screen=panel",
		Frameless:                  true,
		Hidden:                     true,
		AlwaysOnTop:                true,
		DisableResize:              true,
		HideOnFocusLost:            true,
		HideOnEscape:               true,
		BackgroundType:             application.BackgroundTypeTransparent,
		DefaultContextMenuDisabled: true,
		Mac: application.MacWindow{
			Backdrop:     application.MacBackdropTranslucent,
			CornerRadius: 20,
			// 用 AppKit 的 NSPanel（不改激活状态）当菜单栏面板：从别的应用按快捷键弹出时，
			// 不会因为激活应用而把刚拿到的焦点交还给主窗口、让面板立刻收起
			WindowClass:      application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{NonActivating: true, FloatingPanel: true},
		},
	})
	// 面板打开时扫描更勤一些
	p.panel.RegisterHook(events.Common.WindowShow, func(*application.WindowEvent) { p.setPanelOpen(true) })
	p.panel.RegisterHook(events.Common.WindowHide, func(*application.WindowEvent) { p.setPanelOpen(false) })

	// 设置：普通的系统窗口，关掉只是收起来
	p.settings = p.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                       "settings",
		Title:                      "Ploomi 设置",
		Width:                      560,
		Height:                     640,
		MinWidth:                   520,
		MinHeight:                  480,
		URL:                        "/?screen=settings",
		Hidden:                     true,
		BackgroundColour:           application.NewRGB(235, 241, 254),
		DefaultContextMenuDisabled: true,
	})
	p.settings.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		p.settings.Hide()
		e.Cancel()
	})
}

func (p *Ploomi) setupTray() {
	p.tray = p.app.SystemTray.New()
	p.tray.SetTemplateIcon(trayIcon)
	p.tray.SetTooltip("Ploomi")
	menu := p.app.NewMenu()
	menu.Add("打开主窗口").SetAccelerator("Cmd+Shift+P").OnClick(func(*application.Context) { _ = p.ShowMain() })
	menu.Add("设置…").SetAccelerator("Cmd+,").OnClick(func(*application.Context) { _ = p.OpenSettings() })
	menu.AddSeparator()
	menu.Add("退出 Ploomi").SetAccelerator("Cmd+Q").OnClick(func(*application.Context) { p.app.Quit() })
	p.tray.SetMenu(menu)
	// 左键点图标：弹出 / 收起面板；右键出菜单
	p.tray.AttachWindow(p.panel).WindowOffset(6)
}

// 应用菜单：没有它，⌘Q、⌘W 和输入框里的拷贝粘贴都不起作用
func (p *Ploomi) setupMenu() {
	menu := p.app.NewMenu()
	appItem := menu.AddSubmenu("Ploomi")
	appItem.Add("关于 Ploomi").OnClick(func(*application.Context) { p.app.Menu.ShowAbout() })
	appItem.AddSeparator()
	appItem.Add("设置…").SetAccelerator("Cmd+,").OnClick(func(*application.Context) { _ = p.OpenSettings() })
	appItem.AddSeparator()
	appItem.Add("隐藏全部窗口").SetAccelerator("Cmd+H").OnClick(func(*application.Context) { p.hideAll() })
	appItem.Add("退出 Ploomi").SetAccelerator("Cmd+Q").OnClick(func(*application.Context) { p.app.Quit() })

	edit := menu.AddSubmenu("编辑")
	for _, r := range []struct {
		role  application.Role
		label string
	}{
		{application.Undo, "撤销"}, {application.Redo, "重做"}, {application.Cut, "剪切"},
		{application.Copy, "拷贝"}, {application.Paste, "粘贴"}, {application.SelectAll, "全选"},
	} {
		edit.AddRole(r.role).SetLabel(r.label)
	}

	window := menu.AddSubmenu("窗口")
	window.Add("关闭窗口").SetAccelerator("Cmd+W").OnClick(func(*application.Context) {
		for _, w := range []*application.WebviewWindow{p.settings, p.panel, p.main} {
			if w.IsVisible() {
				w.Hide()
				return
			}
		}
	})
	window.Add("主窗口").SetAccelerator("Cmd+1").OnClick(func(*application.Context) { _ = p.ShowMain() })
	window.Add("快捷面板").SetAccelerator("Cmd+2").OnClick(func(*application.Context) { p.ShowPanel() })

	p.app.Menu.SetApplicationMenu(menu)
}

func (p *Ploomi) setPanelOpen(open bool) {
	if p.monitor != nil {
		p.monitor.SetPanelOpen(open)
	}
}

func (p *Ploomi) hideAll() {
	p.main.Hide()
	p.panel.Hide()
	p.settings.Hide()
}
