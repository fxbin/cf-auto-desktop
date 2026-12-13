/**
 * [INPUT]: 定时器、网络切换信号、候选握手与本机代理状态
 * [OUTPUT]: 发布实时质量，摘除持续失败的候选并请求提前优选
 * [POS]: 单个后台循环监测候选，桌面调度器决定是否重扫
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type HealthProbe struct {
	workdir   string
	interval  time.Duration
	failLimit int
	stop      *StopEvent
	wake      chan struct{}
	failures  map[string]int
	slow      int
	previous  int
	lastID    string
}

type LiveQuality struct {
	Text    string
	Delay   int
	Recheck bool
}

type observation struct {
	ip, id, pop string
	ms          int
	ok          bool
}

func NewHealthProbe(wd string, interval time.Duration, limit int) *HealthProbe {
	if interval <= 0 {
		interval = time.Minute
	}
	if limit <= 0 {
		limit = 2
	}
	return &HealthProbe{workdir: wd, interval: interval, failLimit: limit, stop: NewStopEvent(), wake: make(chan struct{}, 1)}
}

func (h *HealthProbe) Stop() { h.stop.Set() }
func (h *HealthProbe) CheckSoon() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// 唤醒与网络切换会产生多次通知。合并后留出时间让网络恢复。
func (h *HealthProbe) Start(log func(string), notify func(LiveQuality)) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-h.stop.C():
			return
		case <-h.wake:
			timer.Reset(4 * time.Second)
		case <-timer.C:
			q, ok := h.tick(log)
			if h.stop.IsSet() {
				return
			}
			if ok {
				notify(q)
			}
			interval := h.interval
			if h.slow == 1 && interval > 15*time.Second {
				interval = 15 * time.Second
			}
			timer.Reset(interval)
		}
	}
}

func (h *HealthProbe) evaluate(rows []observation, current string, delay int) (LiveQuality, []string) {
	var keep []string
	next := map[string]int{}
	alive := 0
	slow := false
	best := 0
	route := "当前线路未知"
	if current == "origin" {
		route = "原节点"
	}
	for _, r := range rows {
		if r.ok {
			alive++
			if best == 0 || r.ms < best {
				best = r.ms
			}
		} else {
			next[r.id] = h.failures[r.id] + 1
		}
		if next[r.id] < h.failLimit {
			keep = append(keep, r.ip)
		}
		if r.id == current {
			route = "当前 " + orDash(r.pop)
			if !r.ok {
				route = "当前握手失败"
				delay = 0
			}
			slow = !r.ok || r.ms > 800 || (current == h.lastID && h.previous > 0 && r.ms > h.previous*2 && r.ms > 300)
			if !slow {
				h.previous = r.ms
			}
		}
	}
	h.lastID = current
	h.failures = next
	if alive == 0 {
		// 整体断网时保留完整候选池，不把离线期间的失败计入恢复后的摘除条件。
		keep = nil
		h.failures = nil
		delay = 0
		h.slow = 0
	} else if slow || alive < len(rows) || delay > 1000 || len(rows) == 1 {
		h.slow++
	} else {
		h.slow = 0
	}
	status := fmt.Sprintf("%s · 可用 %d/%d · 最快握手 %s", route, alive, len(rows), FormatDelayMs(best))
	if delay > 0 {
		status += " · 代理 " + FormatDelayMs(delay)
	}
	return LiveQuality{Text: status, Delay: delay, Recheck: h.slow >= h.failLimit && alive > 0}, keep
}

func (h *HealthProbe) tick(log func(string)) (LiveQuality, bool) {
	path := filepath.Join(h.workdir, "cf-proxies.yaml")
	snapshot, err := os.Stat(path)
	if err != nil {
		return LiveQuality{}, false
	}
	state, err := LoadState(h.workdir, true)
	if err != nil {
		return LiveQuality{}, false
	}
	data, err := LoadYAML(path)
	if err != nil {
		return LiveQuality{}, false
	}
	proxies, _ := data["proxies"].([]any)
	if len(proxies) < 1 || len(proxies) > 5 {
		return LiveQuality{}, false
	}
	rows := make([]observation, len(proxies))
	for i, it := range proxies {
		pm, _ := it.(map[string]any)
		ip, _ := pm["server"].(string)
		if !IPv4(ip) {
			return LiveQuality{}, false
		}
		rows[i] = observation{ip: ip, id: candidateName(state, ip)}
	}
	ctx := h.stop.ctx
	var wg sync.WaitGroup
	for i := range rows {
		wg.Go(func() {
			r := &rows[i]
			sec, pop, ok := probeWS(ctx, r.ip, state.Domain, state.Path, 3*time.Second)
			r.ok, r.pop, r.ms = ok, pop, int(1000*sec)
		})
	}
	ds, current, apiErr := controller(h.workdir).snapshot(ctx)
	wg.Wait()
	delay := 0
	if apiErr == nil {
		if current != "" && current == state.NodeName {
			current = "origin"
		}
		for _, r := range rows {
			if current == r.id {
				delay = ds[current].DelayMs
			}
		}
	}
	poolMu.Lock()
	defer poolMu.Unlock()
	info, err := os.Stat(path)
	if err != nil || !os.SameFile(snapshot, info) || h.stop.IsSet() {
		return LiveQuality{}, false
	}
	q, keep := h.evaluate(rows, current, delay)
	if apiErr != nil {
		q.Text = apiErr.Error() + " · " + q.Text
	}
	if len(keep) == 0 || len(keep) == len(rows) {
		return q, true
	}
	prov, err := GenerateProvider(state, keep)
	if err != nil {
		return q, true
	}
	text, err := YDump(prov)
	if err != nil {
		return q, true
	}
	if err := AtomicWrite(path, text); err != nil {
		log("健康检查未能写入候选池")
		return q, true
	}
	log(fmt.Sprintf("连续失败，已摘除 %d 条候选，剩余 %d 条", len(rows)-len(keep), len(keep)))
	return q, true
}
