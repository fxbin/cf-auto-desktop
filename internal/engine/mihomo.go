/**
 * [INPUT]: 本机 Mihomo 控制接口
 * [OUTPUT]: 读取策略组选择和近期样本，提供指定节点延迟测试
 * [POS]: 为扫描排序补充被动延迟
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// MihomoClient 查询 Clash/Mihomo external-controller 的被动延迟数据。
//
// 设计目标：把 Mihomo `url-test` / `fallback` 持续观测到的节点延迟
// 回传给 CF Auto Desktop，作为主动探测之外的被动信号。
//
// 硬边界：
//   - 只读策略组，按需触发 HTTPS 延迟测试，不切换用户代理
//   - 接口不可用时降级到握手测量
//   - 只信任本地回环地址（127.0.0.1 / ::1）
type MihomoClient struct {
	BaseURL string // 如 http://127.0.0.1:9090
	Secret  string // 可选；Bearer token
	Group   string
	Timeout time.Duration
}

// MihomoDelay 单节点的被动延迟观测。
type MihomoDelay struct {
	Name      string    `json:"name"`
	DelayMs   int       `json:"delay_ms"` // 最近一次 url-test 延迟（0 = 未测/失败）
	SampleN   int       `json:"sample_n"` // history 样本数
	LastSeen  time.Time `json:"last_seen"`
	Available bool      `json:"available"`
}

// NewMihomoClient 默认连 http://127.0.0.1:9090（Mihomo external-controller 默认端口）。
func NewMihomoClient() *MihomoClient {
	return &MihomoClient{
		BaseURL: "http://127.0.0.1:9090",
		Timeout: 2 * time.Second,
	}
}

// 只使用生成配置声明的本机端口。
func controller(wd string) *MihomoClient {
	data, err := os.ReadFile(filepath.Join(wd, "clash-auto.yaml"))
	if err != nil {
		return nil
	}
	base, secret, group := parseController(data)
	if base == "" {
		return nil
	}
	return &MihomoClient{BaseURL: base, Secret: secret, Group: group, Timeout: 2 * time.Second}
}

func (c *MihomoClient) get(ctx context.Context, path string, out any) error {
	if c == nil || !localController(c.BaseURL) {
		return fmt.Errorf("未配置本机控制接口")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(c.BaseURL, "/")+path, nil)
	if err != nil {
		return fmt.Errorf("控制地址无效")
	}
	if c.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.Secret)
	}
	client := &http.Client{Timeout: c.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("本机控制接口不可达")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("控制接口返回 HTTP %d", res.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out) != nil {
		return fmt.Errorf("控制接口响应无效")
	}
	return nil
}

type runtimeNode struct {
	Now     string
	History []struct {
		Time  time.Time
		Delay int
	}
}

func (c *MihomoClient) snapshot(ctx context.Context) (map[string]MihomoDelay, string, error) {
	var data struct{ Proxies map[string]runtimeNode }
	if err := c.get(ctx, "/proxies", &data); err != nil {
		return nil, "", err
	}
	if data.Proxies == nil {
		return nil, "", fmt.Errorf("控制接口未返回代理列表")
	}
	group := c.Group
	if group == "" {
		group = Chooser
	}
	current := data.Proxies[group].Now
	for range 4 {
		next := data.Proxies[current].Now
		if next == "" {
			break
		}
		current = next
	}
	delays := map[string]MihomoDelay{}
	for name, node := range data.Proxies {
		if !strings.HasPrefix(name, "CF-DYN-") {
			continue
		}
		d := MihomoDelay{Name: name}
		for _, sample := range node.History {
			if age := time.Since(sample.Time); age < 0 || age > 10*time.Minute {
				continue
			}
			d.SampleN++
			if sample.Time.After(d.LastSeen) {
				d.DelayMs = sample.Delay
				d.LastSeen = sample.Time
				d.Available = sample.Delay > 0
			}
		}
		delays[name] = d
	}
	return delays, current, nil
}

func (c *MihomoClient) FetchDelays() map[string]MihomoDelay {
	d, _, _ := c.snapshot(context.Background())
	return d
}

func (c *MihomoClient) measure(ctx context.Context, name string) (int, error) {
	var res struct{ Delay int }
	q := url.Values{"url": {healthURL}, "expected": {"204"}, "timeout": {"4000"}}
	probe := *c
	probe.Timeout = 5 * time.Second
	err := probe.get(ctx, "/proxies/"+url.PathEscape(name)+"/delay?"+q.Encode(), &res)
	if err != nil {
		return 0, err
	}
	if res.Delay <= 0 {
		return 0, fmt.Errorf("代理未返回有效延迟")
	}
	return res.Delay, nil
}

// BoostScore 把 Mihomo 被动延迟折算成主动探测的加权分。
// 返回 [0,1] 的权重：延迟越低权重越高；无被动数据时返回中性 0.5。
// 这样主动探测快但 Mihomo 观测慢的 IP 会被降权，反之升权。
func BoostScore(delayMs int, sampleN int) float64 {
	if sampleN == 0 || delayMs <= 0 {
		return 0.5 // 中性
	}
	// 延迟映射：≤50ms → 1.0，500ms → 0.1，>500ms → 0.05
	switch {
	case delayMs <= 50:
		return 1.0
	case delayMs <= 100:
		return 0.9
	case delayMs <= 200:
		return 0.7
	case delayMs <= 350:
		return 0.5
	case delayMs <= 500:
		return 0.3
	default:
		return 0.1
	}
}

// 仅接受本机字面地址，禁止用户信息、路径和重定向。
func localController(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	addr, err := netip.ParseAddrPort(u.Host)
	return err == nil && addr.Port() > 0 && addr.Addr().IsLoopback() && addr.Addr().Zone() == ""
}

// FetchControllerConfig 只读取顶层字段，忽略节点内部的同名字段。
func FetchControllerConfig(clashYAML []byte) (baseURL, secret string) {
	baseURL, secret, _ = parseController(clashYAML)
	return
}

func parseController(data []byte) (string, string, string) {
	var cfg struct {
		Controller string `yaml:"external-controller"`
		Secret     string
		Rules      []string
	}
	if yaml.Unmarshal(data, &cfg) != nil || cfg.Controller == "" {
		return "", "", ""
	}
	base := cfg.Controller
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	if !localController(base) {
		return "", "", ""
	}
	group := Chooser
	if len(cfg.Rules) > 0 && cfg.Rules[len(cfg.Rules)-1] == "MATCH,"+Fallback {
		group = Fallback
	}
	return base, cfg.Secret, group
}

// FormatDelayMs 人类可读延迟。
func FormatDelayMs(ms int) string {
	if ms <= 0 {
		return "-"
	}
	if ms >= 1000 {
		return fmt.Sprintf("%.2fs", float64(ms)/1000)
	}
	return strconv.Itoa(ms) + "ms"
}
