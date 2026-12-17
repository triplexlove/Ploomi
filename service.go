package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"ploomi/internal/core"
	"ploomi/internal/present"
)

// Ploomi 是前端能调用的全部方法（绑定名是 main.Ploomi.*），同时管着窗口、托盘和快捷键。
type Ploomi struct {
	app     *application.App
	cfg     *core.ConfigStore
	monitor *core.Monitor

	main     *application.WebviewWindow
	panel    *application.WebviewWindow
	settings *application.WebviewWindow
	tray     *application.SystemTray

	mu    sync.Mutex
	prefs Prefs
	// hotkey 是当前注册着的快捷键；hotkeyErr 是启动时没注册上的原因
	hotkey    string
	hotkeyErr error
	// lastToggle 是上次切换面板的时间，用来吃掉按住快捷键时的连发事件
	lastToggle time.Time
}

// Prefs 是界面这一侧的偏好，和 core 的 config.json 分开存
type Prefs struct {
	Appearance string `json:"appearance"` // auto | light | dark
	Hotkey     string `json:"hotkey"`     // Wails 加速键，如 Alt+Space
}

const (
	defaultHotkey         = "Alt+Space"
	appearanceAuto        = "auto"
	ignoreServicePrefix   = "service:"
	ignoreProjectPrefix   = "project:"
	ignoreContainerPrefix = "container:"
)

type IgnoredEntry struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Kind      string `json:"kind"`
	IgnoredAt string `json:"ignoredAt"`
}

type Settings struct {
	Appearance          string         `json:"appearance"`
	LaunchAtLogin       bool           `json:"launchAtLogin"`
	Hotkey              string         `json:"hotkey"`
	HotkeyLabel         string         `json:"hotkeyLabel"`
	AIAgentProcessNames []string       `json:"aiAgentProcessNames"`
	Ignored             []IgnoredEntry `json:"ignored"`
}

func prefsPath(dir string) string { return filepath.Join(dir, "prefs.json") }

func loadPrefs(path string) Prefs {
	p := Prefs{Appearance: appearanceAuto, Hotkey: defaultHotkey}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	if p.Appearance != "light" && p.Appearance != "dark" {
		p.Appearance = appearanceAuto
	}
	if p.Hotkey == "" {
		p.Hotkey = defaultHotkey
	}
	return p
}

func (p *Ploomi) configDir() string { return filepath.Dir(core.DefaultConfigPath()) }

// openConfig 打开 ~/Library/Application Support/Ploomi/config.json（和早期 Swift 版共用）
func openConfig() (*core.ConfigStore, error) {
	cfgPath := core.DefaultConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return nil, err
	}
	return core.OpenConfigStore(cfgPath)
}

// newMonitor 用真实的端口来源、进程读取、HTTP 探测和 docker 命令装一个监控器
func newMonitor(store *core.ConfigStore) (*core.Monitor, error) {
	rules, err := core.LoadDefaultRules()
	if err != nil {
		return nil, err
	}
	return core.NewMonitor(core.MonitorDeps{
		Ports:            core.NewLsofPortSource(),
		Processes:        core.NewNativeProcessInspector(),
		Probe:            core.NewHTTPProber(),
		Rules:            rules,
		Config:           store,
		Terminator:       core.SystemProcessTerminator{},
		Containers:       core.NewDockerContainerSource(),
		ContainerStopper: core.NewDockerContainerStopper(),
		Home:             homeDir(),
	}), nil
}

// ServiceStartup 在应用启动时被 Wails 调用：读配置、起监控循环
func (p *Ploomi) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	store, err := openConfig()
	if err != nil {
		return err
	}
	p.cfg = store
	p.prefs = loadPrefs(prefsPath(p.configDir()))
	if err := p.registerHotkey(p.prefs.Hotkey); err != nil {
		p.hotkeyErr = err
		slog.Warn("快捷键没有注册上", "err", err)
	}

	monitor, err := newMonitor(store)
	if err != nil {
		return err
	}
	p.monitor = monitor
	monitor.Subscribe(func(s core.Snapshot) { p.publish(s) })
	go monitor.Run(ctx)
	return nil
}

func (p *Ploomi) publish(s core.Snapshot) {
	if p.app == nil {
		return
	}
	vm := present.Build(s, p.monitor.Stopping(), homeDir())
	p.app.Event.Emit("snapshot", vm)
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
}

/* ---------- 读 ---------- */

func (p *Ploomi) Snapshot() (present.Snapshot, error) {
	if p.monitor == nil {
		return present.Snapshot{}, errors.New("监控还没有启动")
	}
	return present.Build(p.monitor.Current(), p.monitor.Stopping(), homeDir()), nil
}

func (p *Ploomi) Rescan() (present.Snapshot, error) {
	p.monitor.RefreshNow()
	// 等下一轮扫描结果；监控循环是异步的，这里最多等 1.5 秒
	deadline := time.Now().Add(1500 * time.Millisecond)
	before := p.monitor.Current().GeneratedAt
	for time.Now().Before(deadline) {
		if p.monitor.Current().GeneratedAt.After(before) {
			break
		}
		time.Sleep(60 * time.Millisecond)
	}
	return p.Snapshot()
}

func (p *Ploomi) GetSettings() (Settings, error) {
	if p.cfg == nil {
		return Settings{}, errors.New("配置还没有加载")
	}
	c := p.cfg.Current()
	launch, _ := p.app.Autostart.IsEnabled()
	agents := c.AIAgentProcessNames
	if agents == nil {
		agents = []string{}
	}
	s := Settings{
		Appearance:          p.prefs.Appearance,
		LaunchAtLogin:       launch || c.LaunchAtLogin,
		Hotkey:              p.prefs.Hotkey,
		HotkeyLabel:         acceleratorLabel(p.prefs.Hotkey),
		AIAgentProcessNames: agents,
		Ignored:             []IgnoredEntry{},
	}
	for _, it := range c.Ignored {
		s.Ignored = append(s.Ignored, IgnoredEntry{
			ID: ignoreServicePrefix + it.ServiceDirectory + "|" + it.ExecutableName, Title: it.ExecutableName, Detail: it.ServiceDirectory,
			Kind: "service", IgnoredAt: it.IgnoredAt,
		})
	}
	for _, root := range c.IgnoredProjects {
		s.Ignored = append(s.Ignored, IgnoredEntry{ID: ignoreProjectPrefix + root, Title: filepath.Base(root), Detail: root, Kind: "project"})
	}
	for _, name := range c.IgnoredContainers {
		s.Ignored = append(s.Ignored, IgnoredEntry{ID: ignoreContainerPrefix + name, Title: name, Detail: "容器", Kind: "container"})
	}
	return s, nil
}

func (p *Ploomi) SaveSettings(in Settings) (Settings, error) {
	if p.cfg == nil {
		return Settings{}, errors.New("配置还没有加载")
	}
	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	appearanceChanged := in.Appearance != "" && in.Appearance != p.prefs.Appearance
	hotkeyChanged := in.Hotkey != "" && in.Hotkey != p.prefs.Hotkey
	if appearanceChanged || hotkeyChanged {
		p.mu.Lock()
		if appearanceChanged {
			p.prefs.Appearance = in.Appearance
		}
		if hotkeyChanged {
			p.prefs.Hotkey = in.Hotkey
		}
		prefs := p.prefs
		p.mu.Unlock()
		keep(jsonWriteFile(prefsPath(p.configDir()), prefs))
		if hotkeyChanged {
			keep(p.registerHotkey(prefs.Hotkey))
		}
	}
	c := p.cfg.Current()
	if in.LaunchAtLogin != c.LaunchAtLogin {
		p.cfg.SetLaunchAtLogin(in.LaunchAtLogin)
		if in.LaunchAtLogin {
			keep(p.app.Autostart.Enable())
		} else {
			keep(p.app.Autostart.Disable())
		}
	}
	if !sameStrings(in.AIAgentProcessNames, c.AIAgentProcessNames) {
		p.cfg.SetAIProcessNames(in.AIAgentProcessNames)
		p.monitor.RefreshNow()
	}
	out, err := p.GetSettings()
	if err != nil {
		return Settings{}, err
	}
	p.app.Event.Emit("settings", out)
	return out, firstErr
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

/* ---------- 动作 ---------- */

// StopServices 停止一组服务（原生服务结束进程树，容器执行 docker stop），返回统计
func (p *Ploomi) StopServices(ids []string) (present.StopResult, error) {
	parsed := make([]core.ServiceID, 0, len(ids))
	for _, id := range ids {
		if sid, ok := present.ParseID(id); ok {
			parsed = append(parsed, sid)
		}
	}
	if len(parsed) == 0 {
		return present.StopResult{}, nil
	}
	snap := p.monitor.Current()
	names := map[core.ServiceID]string{}
	for _, s := range allServices(snap) {
		names[s.ID] = s.Label
	}
	outcomes := p.monitor.StopServices(context.Background(), parsed)

	var res present.StopResult
	var problems []string
	for id, out := range outcomes {
		if out.IsSuccess() {
			res.Stopped++
			continue
		}
		res.Failed++
		problems = append(problems, fmt.Sprintf("%s %s", names[id], outcomeText(out)))
	}
	sort.Strings(problems)
	res.Message = strings.Join(problems, "；")
	return res, nil
}

func outcomeText(out core.StopOutcome) string {
	switch out {
	case core.StopOutcomeTimeout:
		return "没有退出"
	case core.StopOutcomeNotFound:
		return "已经不在了"
	default:
		return "停止失败"
	}
}

func allServices(s core.Snapshot) []core.Service {
	out := make([]core.Service, 0)
	for _, pr := range s.Projects {
		out = append(out, pr.Services...)
	}
	return append(out, s.Unclassified...)
}

func (p *Ploomi) find(id string) *core.Service {
	sid, ok := present.ParseID(id)
	if !ok {
		return nil
	}
	for _, s := range allServices(p.monitor.Current()) {
		if s.ID == sid {
			x := s
			return &x
		}
	}
	return nil
}

func (p *Ploomi) OpenURL(url string) error {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return fmt.Errorf("只打开 http(s) 地址：%s", url)
	}
	return p.app.Browser.OpenURL(url)
}

// FrontendLog 记录前端没接住的错误，和 Go 的日志写在一起
func (p *Ploomi) FrontendLog(message string) {
	slog.Error("前端", "msg", message)
}

func (p *Ploomi) CopyText(text string) error {
	if !p.app.Clipboard.SetText(text) {
		return errors.New("写入剪贴板失败")
	}
	return nil
}

// Reveal 在 Finder 里显示服务所在目录；容器则在 Docker / OrbStack 里打开
func (p *Ploomi) Reveal(id string) error {
	s := p.find(id)
	if s == nil {
		return errors.New("这个服务已经不在了")
	}
	if s.Container != nil {
		return openContainerApp()
	}
	if s.WorkingDirectory == "" {
		return errors.New("不知道这个进程的工作目录")
	}
	return exec.Command("open", "-R", s.WorkingDirectory).Start()
}

func (p *Ploomi) RevealProject(key string) error {
	if key == present.DockerID {
		return openContainerApp()
	}
	// 项目分组的键是项目根目录；运行时分组的键（node、go…）没有目录可显示
	if key == present.UnassignedID || !strings.HasPrefix(key, "/") {
		return errors.New("这个分组没有对应的目录")
	}
	if _, err := os.Stat(key); err != nil {
		return errors.New("目录不存在了")
	}
	return exec.Command("open", "-R", key).Start()
}

func openContainerApp() error {
	for _, app := range []string{"OrbStack", "Docker", "Podman Desktop"} {
		if _, err := os.Stat("/Applications/" + app + ".app"); err == nil {
			return exec.Command("open", "-a", app).Start()
		}
	}
	return errors.New("没有找到 OrbStack 或 Docker Desktop")
}

func (p *Ploomi) SetPrimary(id string) error {
	s := p.find(id)
	if s == nil {
		return errors.New("这个服务已经不在了")
	}
	if s.Container != nil {
		return errors.New("容器不能设为主入口")
	}
	if s.ProjectRoot == nil {
		return errors.New("认不出项目目录，不能设主入口")
	}
	p.cfg.SetPrimaryOverride(*s.ProjectRoot, s.RelativeDirectory, s.ExecutableName)
	p.monitor.RefreshNow()
	return nil
}

func (p *Ploomi) Ignore(id string) error {
	s := p.find(id)
	if s == nil {
		return errors.New("这个服务已经不在了")
	}
	if s.Container != nil {
		p.cfg.IgnoreContainer(s.Container.Name)
	} else {
		p.cfg.IgnoreService(s.WorkingDirectory, s.ExecutableName)
	}
	p.monitor.RefreshNow()
	return nil
}

// IgnoreGroup 忽略一个分组：项目按目录，容器按名字，运行时分组和未归类按服务逐个忽略
func (p *Ploomi) IgnoreGroup(key string) error {
	snap := p.monitor.Current()
	switch key {
	case present.DockerID:
		seen := map[string]bool{}
		for _, s := range allServices(snap) {
			if s.Container != nil && !seen[s.Container.Name] {
				seen[s.Container.Name] = true
				p.cfg.IgnoreContainer(s.Container.Name)
			}
		}
	case present.UnassignedID:
		for _, s := range snap.Unclassified {
			if s.Container == nil {
				p.cfg.IgnoreService(s.WorkingDirectory, s.ExecutableName)
			}
		}
	default:
		if strings.HasPrefix(key, "/") {
			p.cfg.IgnoreProject(key)
		} else {
			// 运行时分组：逐个忽略
			for _, s := range allServices(snap) {
				if s.Runtime != key && !(key == present.RuntimeOther && s.Runtime == "") {
					continue
				}
				if s.Container != nil {
					p.cfg.IgnoreContainer(s.Container.Name)
				} else {
					p.cfg.IgnoreService(s.WorkingDirectory, s.ExecutableName)
				}
			}
		}
	}
	p.monitor.RefreshNow()
	return nil
}

func (p *Ploomi) Unignore(id string) error {
	switch {
	case strings.HasPrefix(id, ignoreServicePrefix):
		rest := strings.TrimPrefix(id, ignoreServicePrefix)
		i := strings.LastIndex(rest, "|")
		if i < 0 {
			return errors.New("无法识别的忽略项")
		}
		p.cfg.UnignoreService(rest[:i], rest[i+1:])
	case strings.HasPrefix(id, ignoreProjectPrefix):
		p.cfg.UnignoreProject(strings.TrimPrefix(id, ignoreProjectPrefix))
	case strings.HasPrefix(id, ignoreContainerPrefix):
		p.cfg.UnignoreContainer(strings.TrimPrefix(id, ignoreContainerPrefix))
	default:
		return errors.New("无法识别的忽略项")
	}
	p.monitor.RefreshNow()
	return nil
}

/* ---------- 窗口 ---------- */

func (p *Ploomi) ShowMain() error {
	application.InvokeSync(func() {
		p.main.Show()
		p.main.Restore()
		p.main.Focus()
	})
	return nil
}

func (p *Ploomi) ShowPanel() {
	application.InvokeSync(func() { p.tray.ShowWindow() })
}

func (p *Ploomi) HidePanel() error {
	application.InvokeSync(func() { p.panel.Hide() })
	return nil
}

func (p *Ploomi) OpenSettings() error {
	application.InvokeSync(func() {
		p.settings.Show()
		p.settings.Focus()
	})
	return nil
}

func (p *Ploomi) CloseSettings() error {
	application.InvokeSync(func() { p.settings.Hide() })
	return nil
}

/* ---------- 快捷键 ---------- */

func (p *Ploomi) registerHotkey(accelerator string) error {
	p.mu.Lock()
	already := p.hotkey == accelerator
	p.mu.Unlock()
	if already {
		return nil
	}
	gs := p.app.GlobalShortcut
	if err := gs.Register(accelerator, p.togglePanel); err != nil {
		return fmt.Errorf("快捷键 %s 注册不上，可能被别的程序占用了", acceleratorLabel(accelerator))
	}
	// 新的注册上了再注销旧的，中途不会出现没有快捷键的空档
	p.mu.Lock()
	old := p.hotkey
	p.hotkey = accelerator
	p.mu.Unlock()
	if old != "" && old != accelerator {
		if err := gs.Unregister(old); err != nil {
			slog.Warn("旧快捷键没有注销", "err", err)
		}
	}
	return nil
}

// togglePanel 弹出或收起快捷面板。按住快捷键不放时系统会连发按下事件，
// 300 毫秒内的重复只认一次，不然面板会来回闪。
func (p *Ploomi) togglePanel() {
	now := time.Now()
	p.mu.Lock()
	if now.Sub(p.lastToggle) < 300*time.Millisecond {
		p.mu.Unlock()
		return
	}
	p.lastToggle = now
	p.mu.Unlock()
	application.InvokeSync(func() {
		if p.panel.IsVisible() {
			p.panel.Hide()
			return
		}
		p.tray.ShowWindow()
	})
}

// acceleratorLabel 把 Alt+Space 写成 ⌥Space
func acceleratorLabel(acc string) string {
	parts := strings.Split(acc, "+")
	out := make([]string, 0, len(parts))
	for i, part := range parts {
		if i == len(parts)-1 {
			out = append(out, part)
			continue
		}
		switch strings.ToLower(part) {
		case "cmd", "cmdorctrl":
			out = append(out, "⌘")
		case "ctrl":
			out = append(out, "⌃")
		case "alt", "option":
			out = append(out, "⌥")
		case "shift":
			out = append(out, "⇧")
		default:
			out = append(out, part)
		}
	}
	return strings.Join(out, "")
}
