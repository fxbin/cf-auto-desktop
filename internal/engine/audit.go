/**
 * [INPUT]: 已生成的 YAML、系统解析器与路由、候选 TLS 证书
 * [OUTPUT]: 输出不含域名、地址和令牌的检查报告
 * [POS]: 手动诊断配置与运行环境，不改变系统网络设置
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func auditConfig(cfg map[string]any) []string {
	var lines []string
	if cfg["allow-lan"] == true {
		lines = append(lines, "注意 · 已启用局域网访问。")
	}
	address, _ := cfg["external-controller"].(string)
	secret, _ := cfg["secret"].(string)
	switch {
	case address == "":
		lines = append(lines, "控制接口 · 配置未声明 TCP 地址。")
	case !localController("http://" + address):
		lines = append(lines, "注意 · 控制地址非明确回环 IP 或格式异常。")
	case secret == "":
		lines = append(lines, "注意 · 控制接口仅本机可达，但配置未设置密钥。")
	default:
		lines = append(lines, "控制接口 · 回环地址，已设置密钥。")
	}
	dns, _ := cfg["dns"].(map[string]any)
	if dns["enable"] != true {
		lines = append(lines, "注意 · 配置未启用内置 DNS，需核对系统解析器。")
	} else {
		var plain []string
		for _, field := range []string{"nameserver", "fallback", "proxy-server-nameserver", "direct-nameserver", "default-nameserver"} {
			list, _ := dns[field].([]any)
			for _, item := range list {
				s, _ := item.(string)
				if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "tls://") && !strings.HasPrefix(s, "quic://") && !strings.HasPrefix(s, "h3://") {
					plain = append(plain, field)
					break
				}
			}
		}
		if len(plain) > 0 {
			lines = append(lines, "DNS · 存在明文或待核实的解析路径（"+strings.Join(plain, "、")+"）。")
		} else {
			lines = append(lines, "DNS · 常用解析列表未发现明文地址。")
		}
	}
	if cfg["ipv6"] == true || dns["ipv6"] == true {
		lines = append(lines, "IPv6 · 配置允许 IPv6，请核对系统路由。")
	} else {
		lines = append(lines, "IPv6 · 配置未显式启用，系统仍可能有 IPv6 路由。")
	}
	rules, _ := cfg["rules"].([]any)
	if len(rules) > 0 && rules[len(rules)-1] == "MATCH,"+Fallback && cfg["mode"] == "rule" {
		lines = append(lines, "分流 · 默认匹配动态容灾组，前置规则仍生效。")
	} else {
		lines = append(lines, "分流 · 沿用原规则，可能包含直连。")
	}
	return lines
}

func auditSystem(dns, route string) []string {
	resolvers := map[string]bool{}
	for _, line := range strings.Split(dns, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.HasPrefix(fields[0], "nameserver[") {
			continue
		}
		ip, err := netip.ParseAddr(fields[2])
		if err == nil && !ip.IsLoopback() {
			resolvers[ip.String()] = true
		}
	}
	dnsLine := "系统 DNS · 未确认外部解析器。"
	if len(resolvers) > 0 {
		dnsLine = fmt.Sprintf("系统 DNS · 发现 %d 个非回环解析地址，需确认是否由隧道接管。", len(resolvers))
	}
	ipv6 := "系统 IPv6 · 未确认默认路由。"
	for _, line := range strings.Split(route, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "interface:" {
			if strings.HasPrefix(fields[1], "utun") {
				ipv6 = "系统 IPv6 · 默认路由指向隧道。"
			} else {
				ipv6 = "注意 · IPv6 默认路由未指向 utun，存在绕行可能。"
			}
		}
	}
	return []string{dnsLine, ipv6}
}

func SecurityReport(wd string, stop *StopEvent) (string, error) {
	cfg, err := LoadYAML(filepath.Join(wd, "clash-auto.yaml"))
	if err != nil {
		return "", fmt.Errorf("请先生成可用的 Clash 配置")
	}
	lines := auditConfig(cfg)
	ctx, cancel := context.WithTimeout(stop.ctx, 10*time.Second)
	defer cancel()
	dns, _ := exec.CommandContext(ctx, "/usr/sbin/scutil", "--dns").Output()
	route, _ := exec.CommandContext(ctx, "/sbin/route", "-n", "get", "-inet6", "default").Output()
	lines = append(lines, auditSystem(string(dns), string(route))...)
	if _, _, err := controller(wd).snapshot(ctx); err != nil {
		lines = append(lines, "运行时 · "+err.Error())
	} else {
		lines = append(lines, "运行时 · 本机控制接口已响应。")
	}
	lines = append(lines, certificateReport(ctx, wd), "仅检查配置和当前路由，未验证每个应用的 DNS 或 IPv6 出口。")
	if stop.IsSet() {
		return "", fmt.Errorf("检查已取消")
	}
	return strings.Join(lines, "\n\n"), nil
}

// TLS 使用系统受信任根和节点域名，不发送节点凭据。
func certificateReport(ctx context.Context, wd string) string {
	state, err := LoadState(wd, true)
	if err != nil || state.Domain == "" {
		return "证书 · 节点未配置。"
	}
	data, _ := LoadYAML(filepath.Join(wd, "cf-proxies.yaml"))
	nodes, _ := data["proxies"].([]any)
	if len(nodes) == 0 || len(nodes) > 5 {
		return "证书 · 候选池不可用。"
	}
	days := make(chan int, len(nodes))
	for _, item := range nodes {
		node, _ := item.(map[string]any)
		ip, _ := node["server"].(string)
		if !IPv4(ip) || node["skip-cert-verify"] != false || node["servername"] != state.Domain {
			days <- -1
			continue
		}
		go func() {
			d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 4 * time.Second}, Config: &tls.Config{ServerName: state.Domain, MinVersion: tls.VersionTLS12}}
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, "443"))
			if err != nil {
				days <- -1
				return
			}
			defer c.Close()
			leaf := c.(*tls.Conn).ConnectionState().PeerCertificates[0]
			days <- int(time.Until(leaf.NotAfter).Hours() / 24)
		}()
	}
	valid, soonest := 0, 0
	for range nodes {
		n := <-days
		if n < 0 {
			continue
		}
		if valid == 0 || n < soonest {
			soonest = n
		}
		valid++
	}
	if valid == 0 {
		return "注意 · 未能验证候选证书，请检查网络和 TLS 设置。"
	}
	return fmt.Sprintf("证书 · %d/%d 条通过域名及信任链验证，最早 %d 天后过期。", valid, len(nodes), soonest)
}
