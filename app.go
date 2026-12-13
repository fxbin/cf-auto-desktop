/**
 * [INPUT]: 菜单和窗口命令、引擎的本地状态
 * [OUTPUT]: 发布界面快照、实时质量、安全报告和剪贴板内容
 * [POS]: 串行执行用户操作，协调订阅、自适应扫描与退出
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cf-auto-go/internal/engine"
)

type app struct {
	wd                 string
	send               func(any)
	provider           *engine.ProviderServer
	health             *engine.HealthProbe
	timer              *time.Timer
	scheduleID         int
	yamlPath, selected string
	names              []string
	status             string
	mu                 sync.Mutex
	active             *engine.StopEvent
	closing            bool
	pendingNetwork     bool
	preview            string
}

func newApp(wd string, send func(any)) *app {
	return &app{wd: wd, send: send, provider: engine.NewProviderServer(wd)}
}

func (a *app) log(msg string) {
	a.send(map[string]string{"log": time.Now().Format("15:04:05") + "  " + msg})
}

// 停止和退出可随时打断任务。长任务不能阻塞 AppKit。
func (a *app) submit(cmd, value string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || (cmd == "scheduled" && value != strconv.Itoa(a.scheduleID)) {
		return
	}
	if cmd == "quit" || cmd == "stop" {
		a.closing = cmd == "quit"
		if a.active != nil {
			a.active.Set()
		} else if a.closing {
			go a.shutdown()
		}
		return
	}
	if cmd == "network" {
		if a.active != nil {
			a.pendingNetwork = true
		} else if a.health != nil {
			a.health.CheckSoon()
		}
		return
	}
	if cmd == "adaptive" {
		if a.active != nil {
			return
		}
		p, err := engine.ReadPrefs(a.wd)
		if err != nil || !canRescan(p, time.Now()) {
			return
		}
		a.log("线路持续波动，提前执行优选")
		cmd = "scheduled"
	}
	if a.active != nil {
		if cmd == "scheduled" {
			a.timer.Reset(time.Minute)
		} else {
			a.log("请等待当前任务结束")
		}
		return
	}
	stop := engine.NewStopEvent()
	a.active = stop
	go func() {
		scan := cmd == "scan" || cmd == "preview" || cmd == "scheduled"
		a.send(map[string]any{"busy": true, "scanning": scan})
		err := a.execute(cmd, value, stop)
		if err != nil {
			a.status = err.Error()
			a.log(a.status)
			if scan && cmd != "preview" {
				_ = engine.UpdatePrefs(a.wd, func(p *engine.Prefs) { p.LastStatus = a.status })
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		stop.Set()
		a.active = nil
		if a.closing {
			a.shutdown()
			return
		}
		if a.pendingNetwork && a.health != nil {
			a.health.CheckSoon()
		}
		a.pendingNetwork = false
		a.refresh(cmd)
	}()
}

func (a *app) shutdown() {
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
	if a.health != nil {
		a.health.Stop()
	}
	a.provider.Stop()
	a.send(map[string]bool{"quit": true})
}

func canRescan(p engine.Prefs, now time.Time) bool {
	return p.AutoScan && p.ScheduleEnabled && p.Cfst != "" && now.Sub(time.Unix(int64(p.LastAttempt), 0)) >= 30*time.Minute
}

func (a *app) serve() error {
	if err := a.provider.Start(); err != nil {
		return fmt.Errorf("本地订阅服务启动失败，%w", err)
	}
	if a.health == nil {
		a.health = engine.NewHealthProbe(a.wd, time.Minute, 2)
		go a.health.Start(a.log, func(live engine.LiveQuality) {
			a.send(map[string]any{"live": live.Text, "delay": live.Delay})
			if live.Recheck {
				a.submit("adaptive", "")
			}
		})
	}
	return nil
}

func (a *app) refresh(cmd string) {
	p, err := engine.ReadPrefs(a.wd)
	if err != nil {
		a.log(err.Error())
	}
	enabled := p.AutoScan && p.ScheduleEnabled
	if cmd == "start" || cmd == "hours" || cmd == "auto" || cmd == "scan" || cmd == "scheduled" {
		if a.timer != nil {
			a.timer.Stop()
			a.timer = nil
		}
		a.scheduleID++
		id := strconv.Itoa(a.scheduleID)
		if enabled && slices.Contains(engine.IntervalChoices, p.EveryHours) {
			a.timer = time.AfterFunc(time.Duration(p.EveryHours)*time.Hour, func() { a.submit("scheduled", id) })
		}
	}
	latest := "尚无优选记录"
	if len(p.History) > 0 {
		latest = "上次优选 · " + p.History[0]
	}
	if a.preview != "" {
		latest = a.preview
	}
	a.send(map[string]any{
		"latest": latest, "deep": p.DeepTest, "strict": p.StrictMode,
		"history": strings.Join(p.History, "\n"),
		"status":  a.status, "file": a.yamlPath, "nodes": a.names, "selected": a.selected,
		"installed": p.Cfst != "", "auto": enabled, "hours": p.EveryHours,
		"light": p.ScanMode == "light", "login": engine.LoginEnabled(), "busy": false, "scanning": false,
	})
}

func (a *app) execute(cmd, value string, stop *engine.StopEvent) error {
	switch cmd {
	case "start":
		p, err := engine.ReadPrefs(a.wd)
		if err != nil {
			return err
		}
		a.yamlPath, a.names = p.LastYamlPath, p.LastNodes
		st, err := engine.LoadState(a.wd, false)
		if err != nil {
			return err
		}
		if st == nil {
			a.status = "待导入配置"
			a.log("导入原始 YAML 后，选择节点并生成 Clash 配置。")
			return nil
		}
		a.yamlPath, a.names, a.selected = st.YamlPath, st.NodeNames, st.NodeName
		if err := a.serve(); err != nil {
			return err
		}
		a.status = "本地订阅服务运行中"
		a.log("上次状态 · " + p.LastStatus)
	case "import":
		return a.importYAML(value)
	case "generate":
		if a.yamlPath == "" || !slices.Contains(a.names, value) {
			return fmt.Errorf("请先导入 YAML 并选择原节点")
		}
		if _, err := engine.Setup(a.wd, a.yamlPath, value); err != nil {
			return err
		}
		a.preview = ""
		a.selected = value
		if err := a.serve(); err != nil {
			return err
		}
		a.health.CheckSoon()
		a.status = "配置已生成"
		a.log("请复制订阅 URL，在 Clash Party 中导入")
	case "download":
		_, err := engine.DownloadCfst(a.wd, a.log, nil, stop)
		if err != nil {
			return err
		}
		a.status = "测速工具已安装"
	case "tool":
		if _, err := engine.ImportCfst(a.wd, value); err != nil {
			return err
		}
		a.status = "测速工具已导入"
	case "audit":
		text, err := engine.SecurityReport(a.wd, stop)
		if err != nil {
			return err
		}
		a.send(map[string]string{"audit": text})
		a.status = "安全检查完成"
	case "scan", "preview", "scheduled":
		a.preview = ""
		preview := cmd == "preview"
		report, err := engine.DoScan(a.wd, stop, a.log, preview, "", "", "")
		if err != nil {
			return err
		}
		switch {
		case preview:
			if report.Qualified > 0 {
				a.preview = "预览 · " + report.Best.Summary()
			} else {
				a.preview = "预览 · 无合格候选"
			}
			a.status = fmt.Sprintf("预览完成 · %d 个合格", report.Qualified)
		case len(report.Chosen) < 2:
			a.status = "候选不足，保留旧池"
		default:
			a.status = fmt.Sprintf("已更新 %d 个候选", len(report.Chosen))
			if a.health != nil {
				a.health.CheckSoon()
			}
		}
		a.log(a.status)
	case "rollback":
		ok, err := engine.Rollback(a.wd)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("尚无可回滚历史")
		}
		a.preview = ""
		if a.health != nil {
			a.health.CheckSoon()
		}
		a.status = "已回滚候选池"
	case "copy", "config":
		urls, err := engine.ProviderURLs(a.wd)
		if err != nil {
			return err
		}
		if urls == nil {
			return fmt.Errorf("请先生成 Clash 配置")
		}
		if cmd == "copy" {
			if err := a.serve(); err != nil {
				return err
			}
			a.send(map[string]string{"copy": urls["config"]})
			a.log("订阅 URL 已复制")
		} else {
			path := filepath.Join(a.wd, "clash-auto.yaml")
			if _, err := os.Stat(path); err != nil {
				return err
			}
			a.send(map[string]string{"reveal": path, "copy": path})
		}
	case "folder":
		a.send(map[string]string{"folder": a.wd})
	case "login":
		return engine.SetLogin(value == "1")
	case "auto", "hours", "light", "deep", "strict":
		if cmd == "deep" && value == "1" && !engine.CoreAvailable() {
			return fmt.Errorf("需要安装 Clash Party 才能开启深度测速")
		}
		if cmd == "strict" {
			a.status = "重新生成并刷新订阅后生效"
		}
		hours, _ := strconv.Atoi(value)
		if cmd == "hours" && !slices.Contains(engine.IntervalChoices, hours) {
			return fmt.Errorf("无效扫描间隔")
		}
		return engine.UpdatePrefs(a.wd, func(p *engine.Prefs) {
			switch cmd {
			case "strict":
				p.StrictMode = value == "1"
			case "deep":
				p.DeepTest = value == "1"
			case "hours":
				p.EveryHours = hours
			case "auto":
				p.AutoScan = value == "1"
				p.ScheduleEnabled = p.AutoScan
			case "light":
				p.ScanMode = "standard"
				if value == "1" {
					p.ScanMode = "light"
				}
			}
		})
	default:
		return fmt.Errorf("未知操作")
	}
	return nil
}

func (a *app) importYAML(path string) error {
	cfg, err := engine.LoadYAML(path)
	if err != nil {
		return err
	}
	var names []string
	preferred := ""
	for _, node := range engine.EligibleNodes(cfg) {
		name, _ := node["name"].(string)
		if name == "" {
			continue
		}
		names = append(names, name)
		if preferred == "" && !engine.IPv4(fmt.Sprint(node["server"])) {
			preferred = name
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("未找到 VLESS + WS + TLS 节点")
	}
	if preferred == "" {
		preferred = names[0]
	}
	if err := engine.UpdatePrefs(a.wd, func(p *engine.Prefs) { p.LastYamlPath = path; p.LastNodes = names }); err != nil {
		return err
	}
	a.yamlPath, a.names, a.selected = path, names, preferred
	a.status = fmt.Sprintf("已导入 %d 个节点", len(names))
	return nil
}
