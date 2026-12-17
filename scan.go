package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"ploomi/internal/present"
)

// runScan 扫描一次并打印结果，是 `Ploomi scan` 命令的实现：
//
//	Ploomi scan          表格（和界面里看到的一致）
//	Ploomi scan -json    界面拿到的视图模型
//	Ploomi scan -probe   等 HTTP 探测结束再打印（默认等 3.5 秒）
//
// 用的是和桌面应用相同的配置文件（config.json）和识别规则。
func runScan(args []string, out io.Writer) int {
	flags := flag.NewFlagSet("scan", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "以 JSON 输出视图模型")
	noProbe := flags.Bool("no-probe", false, "不等 HTTP 探测")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(out, "用法：Ploomi scan [-json] [-no-probe]")
		return 2
	}

	store, err := openConfig()
	if err != nil {
		fmt.Fprintln(out, "读不了配置：", err)
		return 1
	}
	monitor, err := newMonitor(store)
	if err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if *noProbe {
		// 只做一轮扫描：不等探测
		monitor.RefreshNow()
	} else if _, err := monitor.RunOnce(ctx); err != nil {
		fmt.Fprintln(out, "扫描出错：", err)
		return 1
	}
	snapshot := present.Build(monitor.Current(), monitor.Stopping(), homeDir())

	if *asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(snapshot); err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		return 0
	}
	if snapshot.Scan.Failed {
		fmt.Fprintf(out, "读取端口失败：%s\n\n", snapshot.Scan.Message)
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "状态\t端口\t运行时\t服务\t归属\t分组")
	for _, project := range snapshot.Projects {
		for _, s := range project.Services {
			ports := make([]string, 0, len(s.Ports))
			for _, port := range s.Ports {
				ports = append(ports, fmt.Sprintf(":%d", port))
			}
			status := s.Status
			if s.Error != "" {
				status += " " + s.Error
			}
			owner := s.Owner
			if s.Agent != "" {
				owner += "(" + s.Agent + ")"
			}
			name := project.Name
			if s.Dir != "" && project.Kind == present.KindProject {
				name += " · " + s.Dir
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", status, strings.Join(ports, " "), s.Runtime, s.Label, owner, name)
		}
	}
	table.Flush()
	fmt.Fprintf(out, "\n%d 个分组 · %d 个服务 · 扫描于 %s\n", len(snapshot.Projects), countServices(snapshot), time.Now().Format("15:04:05"))
	return 0
}

func countServices(snapshot present.Snapshot) int {
	n := 0
	for _, project := range snapshot.Projects {
		n += len(project.Services)
	}
	return n
}
