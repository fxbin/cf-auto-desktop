/**
 * [INPUT]: 合成线路、临时配置和确定性时延
 * [OUTPUT]: 验证优选、持久化、全代理规则与离线保护
 * [POS]: 隔离网络，覆盖扫描和健康检查决策
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQualityRank(t *testing.T) {
	stable := CandidateResult{IP: "A", Success: 4, Attempts: 4, Median: 0.11, P90: 0.12, HasMedian: true, ProtoOK: true}
	unstable := stable
	unstable.IP = "B"
	unstable.Median = .08
	unstable.P90 = .6
	unstable.Success = 3
	names := map[string]string{"A": "a", "B": "b"}
	rows := []CandidateResult{unstable, stable}
	best := func(delays map[string]MihomoDelay, speeds map[string]float64, history CandidateMetaMap, current string) string {
		return rank(rows, names, delays, speeds, history, current)[0].ip
	}
	if best(nil, nil, nil, "") != "A" {
		t.Fatal("稳定线路应优先")
	}
	rows[0] = stable
	rows[0].IP = "B"
	if best(nil, map[string]float64{"a": 10, "b": 1}, nil, "") != "A" {
		t.Fatal("下载速度未计入")
	}
	if best(map[string]MihomoDelay{"a": {SampleN: 1, DelayMs: 60}, "b": {SampleN: 1, DelayMs: 400}}, nil, nil, "") != "A" {
		t.Fatal("代理延迟未计入")
	}
	if best(nil, nil, CandidateMetaMap{"B": {Identity: "b", LastValidated: time.Now().Unix(), Rounds: 5, Stability: 0.1}}, "") != "A" {
		t.Fatal("历史未计入")
	}
	if best(nil, nil, nil, "a") != "A" {
		t.Fatal("同分应保留当前线路")
	}
	rows[1].Success = 1
	if len(rank(rows, names, nil, nil, nil, "a")) != 1 {
		t.Fatal("低成功率线路不应入选")
	}
}

func TestProbeDecision(t *testing.T) {
	h := NewHealthProbe(t.TempDir(), time.Minute, 2)
	rows := []observation{{ip: "a", id: "a", ok: true, ms: 100}, {ip: "b", id: "b", ok: true, ms: 110}}
	h.evaluate(rows, "a", 100)
	rows[0].ms = 500
	q, _ := h.evaluate(rows, "a", 100)
	if q.Recheck {
		t.Fatal("单次波动触发扫描")
	}
	if q, _ = h.evaluate(rows, "a", 100); !q.Recheck {
		t.Fatal("持续波动未触发复测")
	}
	rows[0].ok = false
	if _, keep := h.evaluate(rows, "a", 0); len(keep) != 2 {
		t.Fatal("单次失败误删")
	}
	if _, keep := h.evaluate(rows, "a", 0); !slices.Equal(keep, []string{"b"}) {
		t.Fatal("持续失败未摘除")
	}
	rows[1].ok = false
	for range 3 {
		if q, keep := h.evaluate(rows, "a", 0); q.Recheck || keep != nil {
			t.Fatal("离线应保持候选池")
		}
	}
	rows[1].ok = true
	if _, keep := h.evaluate(rows, "a", 0); len(keep) != 2 {
		t.Fatal("离线失败不应累计")
	}
}

func TestScanHistoryAndPreview(t *testing.T) {
	wd := t.TempDir()
	_, err := Setup(wd, writeSample(t, wd), "VLESS-WS-TLS")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(wd, "mock.csv")
	if err := os.WriteFile(file, []byte("ip\n192.0.2.1\n192.0.2.2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	probe := func(ip, domain, path string, repeat int, stop *StopEvent) CandidateResult {
		return CandidateResult{IP: ip, Median: .1, Success: 4, Attempts: 4, P90: .11, ProtoOK: true, HasMedian: true, PoP: "HKG"}
	}
	if err := UpdatePrefs(wd, func(p *Prefs) { p.History = make([]string, 24) }); err != nil {
		t.Fatal(err)
	}
	for _, preview := range []bool{true, false, false} {
		report, err := runScan(wd, nil, nil, preview, "", file, "standard", probe)
		if err != nil || len(report.Chosen) != 2 || report.Best.Score < 50 {
			t.Fatal(report, err)
		}
		p, _ := ReadPrefs(wd)
		if len(p.History) != 24 || (p.History[0] == "") != preview {
			t.Fatal("预览修改历史或未限制条数")
		}
		if preview && len(LoadCandidateMeta(wd)) != 0 {
			t.Fatal("预览写入评分历史")
		}
	}
	backup, err := LoadYAML(filepath.Join(wd, "cf-proxies.previous.yaml"))
	if err != nil || backup["proxies"].([]any)[0].(map[string]any)["server"] != Seeds[0] {
		t.Fatal("重复扫描覆盖了回滚版本")
	}
}

func TestGuardedRulesAndAudit(t *testing.T) {
	wd := t.TempDir()
	src := writeSample(t, wd)
	original := strings.Replace(sampleNodeYAML, "rules:\n", "rules:\n  - DOMAIN,blocked.invalid,REJECT\n", 1)
	if err := os.WriteFile(src, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	for _, strict := range []bool{false, true, false} {
		if err := UpdatePrefs(wd, func(p *Prefs) { p.StrictMode = strict }); err != nil {
			t.Fatal(err)
		}
		out, err := Setup(wd, src, "VLESS-WS-TLS")
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadYAML(out)
		if err != nil {
			t.Fatal(err)
		}
		rules := fmt.Sprint(cfg["rules"])
		if !strings.Contains(rules, "REJECT") || strings.Contains(rules, "DIRECT") == strict || strings.Contains(rules, "MATCH,"+Fallback) != strict {
			t.Fatal(rules)
		}
		raw, _ := os.ReadFile(src)
		if string(raw) != original {
			t.Fatal("覆盖原始配置")
		}
	}
	cfg := map[string]any{"allow-lan": true, "external-controller": "0.0.0.0:9090", "secret": "do-not-log", "dns": map[string]any{"enable": true, "nameserver": []any{"192.0.2.1"}}}
	lines := append(auditConfig(cfg), auditSystem("nameserver[0] : 192.0.2.1", "interface: en0")...)
	summary := strings.Join(lines, " ")
	for _, key := range []string{"局域网", "回环", "明文", "IPv6", "绕行"} {
		if !strings.Contains(summary, key) {
			t.Error(key)
		}
	}
	if strings.Contains(summary, "192.0.2.1") || strings.Contains(summary, "do-not-log") {
		t.Fatal("报告暴露地址或凭据")
	}
}

func TestStableRouteIdentity(t *testing.T) {
	s := &State{Domain: "example.com", Path: "/a", NodeName: "a", Node: map[string]any{}}
	a, b := "192.0.2.1", "192.0.2.2"
	pool1, _ := GenerateProvider(s, []string{a, b})
	pool2, _ := GenerateProvider(s, []string{b, a})
	name := pool1["proxies"].([]any)[0].(map[string]any)["name"]
	if name != pool2["proxies"].([]any)[1].(map[string]any)["name"] || name == candidateName(s, b) {
		t.Fatal("线路串号")
	}
	s.Path = "/b"
	if name == candidateName(s, a) {
		t.Fatal("不同代理路径复用了历史")
	}
}
