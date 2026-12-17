// Package present 把 core 的扫描结果整理成界面直接使用的视图模型：
// 同一进程（或同一容器）的多个端口合并成一行；所有容器归到 Docker 分组，
// 认不出项目的服务归到“未归类”。这里只做整理和排序，不判断服务是什么、属于谁——那是 core 的事。
package present

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ploomi/internal/core"
)

// 界面用的状态：core 的 normal 叫 running，异常带一个简短的原因
const (
	StatusRunning  = "running"
	StatusStarting = "starting"
	StatusError    = "error"
)

// 分组的三种来源：真实项目、Docker 虚拟分组、未归类虚拟分组
const (
	KindProject    = "project"
	KindDocker     = "docker"
	KindUnassigned = "unassigned"
)

// DockerID / UnassignedID 是两个虚拟分组的 id
const (
	DockerID     = "docker"
	UnassignedID = "unassigned"
)

// RuntimeOther 是认不出运行时时的键，和前端的 RUNTIME 表一致
const RuntimeOther = "other"

type HTTPInfo struct {
	// Probed 为 true 表示探测过：status 为 0 表示没等到响应（latencyMs 小于 0 是超时，否则是被拒绝）
	Probed      bool   `json:"probed"`
	Status      int    `json:"status"`
	ContentType string `json:"contentType"`
	LatencyMs   int    `json:"latencyMs"`
	HTML        bool   `json:"html"`
}

type Container struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Image          string `json:"image"`
	ComposeProject string `json:"composeProject"`
	Mapping        string `json:"mapping"`
}

// Service 是界面里的一行：通常是“一个进程的一个端口”，同一进程的多个端口会并进来
type Service struct {
	// IDs 是这一行背后的 core 服务 id（每个端口一个），停止、设主入口时原样传回去
	IDs     []string `json:"ids"`
	Label   string   `json:"label"`
	Runtime string   `json:"runtime"`
	Ports   []int    `json:"ports"`
	Status  string   `json:"status"`
	// Error 是异常旁的短标签，如 "502"、"超时"
	Error     string   `json:"error"`
	Owner     string   `json:"owner"`
	Agent     string   `json:"agent"`
	PID       int      `json:"pid"`
	Exe       string   `json:"exe"`
	Cmd       string   `json:"cmd"`
	Dir       string   `json:"dir"`
	StartedAt string   `json:"startedAt"`
	URL       string   `json:"url"`
	HTTP      HTTPInfo `json:"http"`
	Primary   bool     `json:"primary"`
	// Container 只对 Docker 服务有值
	Container *Container `json:"container,omitempty"`
}

type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Path 是完整路径，Dir 是缩写了家目录的显示路径
	Path      string    `json:"path"`
	Dir       string    `json:"dir"`
	Kind      string    `json:"kind"`
	Temporary bool      `json:"temporary"`
	Services  []Service `json:"services"`
}

type ScanState struct {
	Failed  bool      `json:"failed"`
	Message string    `json:"message"`
	Since   time.Time `json:"since"`
}

type Snapshot struct {
	Projects    []Project `json:"projects"`
	GeneratedAt time.Time `json:"generatedAt"`
	Scan        ScanState `json:"scan"`
	// Stopping 是正在停止中的服务 id
	Stopping []string `json:"stopping"`
}

type StopResult struct {
	Stopped int    `json:"stopped"`
	Failed  int    `json:"failed"`
	Message string `json:"message,omitempty"`
}

// tempRoots 里的目录下面的项目算临时项目（目录本身永远不会是项目根，core 已经排除）
var tempRoots = []string{"/tmp", "/private/tmp", "/private/var/folders"}

func IsTemporary(root string) bool {
	for _, t := range tempRoots {
		if strings.HasPrefix(root, t+"/") {
			return true
		}
	}
	return false
}

// Abbrev 把家目录缩写成 ~，只用于显示
func Abbrev(path, home string) string {
	if home != "" && path != "" {
		if path == home {
			return "~"
		}
		if strings.HasPrefix(path, home+"/") {
			return "~" + path[len(home):]
		}
	}
	return path
}

// ParseID 把前端拿到的服务 id（Service.IDs 里的一个）还原成 core 的 id，格式是
// "<pid>-<port>-<秒>.<微秒>"，和 core.ServiceID.String() 相对应。
func ParseID(id string) (core.ServiceID, bool) {
	first := strings.IndexByte(id, '-')
	last := strings.LastIndexByte(id, '-')
	if first <= 0 || last <= first {
		return core.ServiceID{}, false
	}
	pid, err := strconv.Atoi(id[:first])
	if err != nil {
		return core.ServiceID{}, false
	}
	port, err := strconv.ParseUint(id[first+1:last], 10, 16)
	if err != nil {
		return core.ServiceID{}, false
	}
	stamp := id[last+1:]
	sec, micro := stamp, "0"
	if dot := strings.IndexByte(stamp, '.'); dot >= 0 {
		sec, micro = stamp[:dot], stamp[dot+1:]
	}
	seconds, err := strconv.ParseUint(sec, 10, 64)
	if err != nil {
		return core.ServiceID{}, false
	}
	microseconds, err := strconv.ParseUint(micro, 10, 64)
	if err != nil {
		return core.ServiceID{}, false
	}
	return core.ServiceID{PID: pid, Port: uint16(port), StartTime: core.ProcessStartTime{Seconds: seconds, Microseconds: microseconds}}, true
}

type row struct {
	key   string
	svcs  []core.Service
	ports []int
}

// rowKey 让同一个进程（同一次启动）或同一个容器的端口落在同一行
func rowKey(s core.Service) string {
	if s.Container != nil {
		return "c:" + s.Container.ID
	}
	return fmt.Sprintf("p:%d:%d.%06d", s.PID, s.StartTime.Seconds, s.StartTime.Microseconds)
}

// groupRows 把服务按行归并：每行里主入口排第一，其余按端口
func groupRows(svcs []core.Service) []row {
	order := []string{}
	byKey := map[string]*row{}
	for _, s := range svcs {
		k := rowKey(s)
		r, ok := byKey[k]
		if !ok {
			r = &row{key: k}
			byKey[k] = r
			order = append(order, k)
		}
		r.svcs = append(r.svcs, s)
	}
	rows := make([]row, 0, len(order))
	for _, k := range order {
		r := byKey[k]
		sort.SliceStable(r.svcs, func(i, j int) bool {
			if r.svcs[i].IsPrimary != r.svcs[j].IsPrimary {
				return r.svcs[i].IsPrimary
			}
			if r.svcs[i].Port != r.svcs[j].Port {
				return r.svcs[i].Port < r.svcs[j].Port
			}
			return r.svcs[i].ID.String() < r.svcs[j].ID.String()
		})
		for _, s := range r.svcs {
			r.ports = append(r.ports, int(s.Port))
		}
		rows = append(rows, *r)
	}
	return rows
}

// rowStatus 在多个端口里取最差的：有异常就是异常，其次启动中
func rowStatus(svcs []core.Service) (string, string) {
	status, msg := StatusRunning, ""
	for _, s := range svcs {
		switch s.Status {
		case core.StatusAbnormal:
			if status != StatusError {
				status, msg = StatusError, errorLabel(s)
			}
		case core.StatusStarting:
			if status == StatusRunning {
				status = StatusStarting
			}
		}
	}
	return status, msg
}

// errorLabel 是异常旁的短标签：有响应码就写响应码，超时写“超时”
func errorLabel(s core.Service) string {
	if s.Probe.Responded && s.Probe.StatusCode > 0 {
		return strconv.Itoa(s.Probe.StatusCode)
	}
	if s.Probe.LatencyMs < 0 {
		return "超时"
	}
	return "无响应"
}

func httpInfo(s core.Service) HTTPInfo {
	h := HTTPInfo{Status: s.Probe.StatusCode, ContentType: s.Probe.ContentType, LatencyMs: s.Probe.LatencyMs, HTML: s.Probe.IsHTML}
	switch {
	case s.Probe.Responded:
		h.Probed = true
	case s.Status == core.StatusAbnormal:
		// 探测过但没等到响应；core 用 LatencyMs < 0 表示超时
		h.Probed, h.Status = true, 0
	}
	if h.ContentType != "" {
		h.ContentType = strings.SplitN(h.ContentType, ";", 2)[0]
	}
	return h
}

// CommandLine 给人看的命令行：太长时截断
func CommandLine(args []string, exe string) string {
	parts := make([]string, 0, len(args))
	for i, a := range args {
		if i == 0 {
			continue // argv[0] 就是可执行文件路径，换成进程名
		}
		parts = append(parts, clip(a, 80))
	}
	return clip(strings.TrimSpace(exe+" "+strings.Join(parts, " ")), 180)
}

// clip 把超过 max 字节的字符串截到 max 字节并加省略号，不会把一个汉字切成两半
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func mappingText(c *core.Container) string {
	parts := make([]string, 0, len(c.Published))
	for _, pp := range c.Published {
		from := strconv.Itoa(int(pp.ContainerPort))
		if pp.Proto != "" && pp.Proto != "tcp" {
			from += "/" + pp.Proto
		}
		parts = append(parts, fmt.Sprintf("容器 %s → 主机 %d", from, pp.HostPort))
	}
	return strings.Join(parts, "、")
}

func startedText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func presentRow(r row, home string) Service {
	lead := r.svcs[0] // 主入口那一项，否则是端口最小的
	s := Service{
		Label: lead.Label, Runtime: lead.Runtime, Ports: r.ports, Owner: string(lead.Ownership.Kind), Agent: lead.Ownership.Agent,
		PID: lead.PID, Exe: lead.ExecutableName, Dir: Abbrev(lead.WorkingDirectory, home), StartedAt: startedText(lead.StartedAt),
		URL: lead.URL(), HTTP: httpInfo(lead),
	}
	if s.Runtime == "" {
		s.Runtime = RuntimeOther
	}
	for _, x := range r.svcs {
		s.IDs = append(s.IDs, x.ID.String())
		if x.IsPrimary {
			s.Primary = true
		}
	}
	s.Status, s.Error = rowStatus(r.svcs)
	if c := lead.Container; c != nil {
		cmd := c.Image
		if c.ComposeProject != "" {
			cmd += " · compose " + c.ComposeProject
		}
		s.Cmd = cmd
		s.Container = &Container{ID: c.ID, Name: c.Name, Image: c.Image, ComposeProject: c.ComposeProject, Mapping: mappingText(c)}
	} else {
		s.Cmd = CommandLine(lead.Arguments, lead.ExecutableName)
	}
	return s
}

func projectVM(id, name, path, kind string, temporary bool, rows []row, home string) Project {
	svcs := make([]Service, 0, len(rows))
	for _, r := range rows {
		svcs = append(svcs, presentRow(r, home))
	}
	// 主入口的行排最前，其余按端口
	sort.SliceStable(svcs, func(i, j int) bool {
		if svcs[i].Primary != svcs[j].Primary {
			return svcs[i].Primary
		}
		return svcs[i].Ports[0] < svcs[j].Ports[0]
	})
	if len(svcs) == 0 {
		svcs = []Service{}
	}
	return Project{ID: id, Name: name, Path: path, Dir: Abbrev(path, home), Kind: kind, Temporary: temporary, Services: svcs}
}

// Build 把一次扫描的结果变成视图模型。home 用来把路径缩写成 ~。
func Build(s core.Snapshot, stopping map[core.ServiceID]bool, home string) Snapshot {
	out := Snapshot{
		GeneratedAt: time.Now(),
		Scan:        ScanState{Failed: s.ScanState.Failed, Message: s.ScanState.Message, Since: s.ScanState.Since},
		Projects:    []Project{},
		Stopping:    []string{},
	}
	for id := range stopping {
		out.Stopping = append(out.Stopping, id.String())
	}
	sort.Strings(out.Stopping)

	// 容器一律进 Docker 分组（哪怕 core 按compose 目录把它归进了某个项目），
	// 一个项目里只剩容器时这个项目就不出现
	var docker, unassigned []core.Service
	for _, p := range s.Projects {
		native := make([]core.Service, 0, len(p.Services))
		for _, svc := range p.Services {
			if svc.Container != nil {
				docker = append(docker, svc)
			} else {
				native = append(native, svc)
			}
		}
		if len(native) == 0 {
			continue
		}
		name := p.DisplayName
		if name == "" {
			name = p.Name
		}
		out.Projects = append(out.Projects, projectVM(p.Root, name, p.Root, KindProject, IsTemporary(p.Root), groupRows(native), home))
	}
	for _, svc := range s.Unclassified {
		if svc.Container != nil {
			docker = append(docker, svc)
		} else {
			unassigned = append(unassigned, svc)
		}
	}
	if len(docker) > 0 {
		out.Projects = append(out.Projects, projectVM(DockerID, "Docker", "正在运行的容器", KindDocker, false, groupRows(docker), home))
	}
	if len(unassigned) > 0 {
		out.Projects = append(out.Projects, projectVM(UnassignedID, "未归类", "认不出项目目录的服务", KindUnassigned, false, groupRows(unassigned), home))
	}

	// 真实项目按名字排，Docker 和未归类两个虚拟分组放在最后
	rank := func(kind string) int {
		switch kind {
		case KindProject:
			return 0
		case KindDocker:
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(out.Projects, func(i, j int) bool {
		if rank(out.Projects[i].Kind) != rank(out.Projects[j].Kind) {
			return rank(out.Projects[i].Kind) < rank(out.Projects[j].Kind)
		}
		return strings.ToLower(out.Projects[i].Name) < strings.ToLower(out.Projects[j].Name)
	})
	return out
}
