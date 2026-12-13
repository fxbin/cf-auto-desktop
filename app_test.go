/**
 * [INPUT]: 隔离目录和模拟菜单命令
 * [OUTPUT]: 验证旧偏好迁移、计时器和关闭行为
 * [POS]: 测试桌面调度，不启动 AppKit 和网络服务
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package main

import (
	"cf-auto-go/internal/engine"
	"testing"
	"time"
)

func TestMenuLifecycle(t *testing.T) {
	wd := t.TempDir()
	t.Setenv("HOME", wd)
	if err := engine.UpdatePrefs(wd, func(p *engine.Prefs) { p.AutoScan = true }); err != nil {
		t.Fatal(err)
	}
	events := make(chan any, 20)
	a := newApp(wd, func(e any) { events <- e })
	invoke := func(cmd, value string) map[string]any {
		t.Helper()
		a.submit(cmd, value)
		for {
			select {
			case e := <-events:
				if s, ok := e.(map[string]any); ok && s["busy"] == false {
					return s
				}
			case <-time.After(2 * time.Second):
				t.Fatal("未收到状态", cmd)
			}
		}
	}
	if invoke("start", "")["auto"] != false || a.timer != nil {
		t.Fatal("旧版默认值不能触发定时任务")
	}
	if invoke("auto", "1")["auto"] != true || a.timer == nil {
		t.Fatal("启用定时器失败")
	}
	if invoke("hours", "12")["hours"] != 12 {
		t.Fatal("间隔未保存")
	}
	if invoke("light", "1")["light"] != true {
		t.Fatal("模式未保存")
	}
	if invoke("auto", "0")["auto"] != false || a.timer != nil {
		t.Fatal("定时器未关闭")
	}
	a.submit("quit", "")
	select {
	case e := <-events:
		if !e.(map[string]bool)["quit"] {
			t.Fatal("未退出")
		}
	case <-time.After(time.Second):
		t.Fatal("退出超时")
	}
}

func TestAdaptiveCooldown(t *testing.T) {
	now := time.Now()
	p := engine.Prefs{Cfst: "fixture", AutoScan: true, LastAttempt: float64(now.Unix())}
	if canRescan(p, now.Add(time.Hour)) {
		t.Fatal("未开启应保持静默")
	}
	p.ScheduleEnabled = true
	if canRescan(p, now.Add(time.Minute)) {
		t.Fatal("未限频")
	}
	if !canRescan(p, now.Add(31*time.Minute)) {
		t.Fatal("未恢复")
	}
}
