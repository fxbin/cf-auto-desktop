/**
 * [INPUT]: 已通过握手的候选、Clash Party 本机内核
 * [OUTPUT]: 按候选独立测量代理 HTTPS 状态、延迟和限量下载
 * [POS]: 扫描的可选复测阶段，不写用户配置或切换系统代理
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	corePath    = "/Applications/Clash Party.app/Contents/Resources/sidecar/mihomo"
	downloadURL = "https://speed.cloudflare.com/__down?bytes=1048576"
	sampleSize  = 1 << 20
)

func CoreAvailable() bool {
	info, err := os.Stat(corePath)
	return err == nil && info.Mode().IsRegular()
}

// 每个本机监听器只允许一条指定出口。兜底拒绝，防止误测本机直连。
func routeConfig(nodes []map[string]any) (string, []*url.URL, error) {
	secret, err := NewToken()
	if err != nil {
		return "", nil, err
	}
	var listeners []map[string]any
	var urls []*url.URL
	var reserved []net.Listener
	defer func() {
		for _, l := range reserved {
			l.Close()
		}
	}()
	for i, node := range nodes {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return "", nil, err
		}
		reserved = append(reserved, l)
		addr := l.Addr().(*net.TCPAddr)
		listeners = append(listeners, map[string]any{
			"name": fmt.Sprintf("trial-%d", i), "type": "http", "listen": "127.0.0.1", "port": addr.Port,
			"users": []any{map[string]any{"username": "local", "password": secret}}, "proxy": node["name"],
		})
		urls = append(urls, &url.URL{Scheme: "http", Host: addr.String(), User: url.UserPassword("local", secret)})
	}
	config, err := YDump(map[string]any{"proxies": nodes, "listeners": listeners, "mode": "rule", "rules": []string{"MATCH,REJECT"}, "log-level": "silent", "allow-lan": false})
	return config, urls, err
}

func withCore(ctx context.Context, nodes []map[string]any, run func([]*url.URL) error) error {
	dir, err := os.MkdirTemp("", "cf-route-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// 使用普通用户权限的临时副本，不继承安装文件的 setuid 位。
	binary := filepath.Join(dir, "mihomo")
	if err := copyFile(corePath, binary); err != nil {
		return fmt.Errorf("请安装 Clash Party 或关闭深度测速")
	}
	if err := os.Chmod(binary, 0700); err != nil {
		return err
	}
	config, urls, err := routeConfig(nodes)
	if err != nil {
		return fmt.Errorf("无法准备隔离测速配置")
	}
	cmd := exec.CommandContext(ctx, binary, "-d", dir, "-f", "/dev/stdin")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	cmd.Stdin = strings.NewReader(config)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法启动独立测速内核")
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() { _ = cmd.Process.Kill(); <-done }()
	ready, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	for _, u := range urls {
		for {
			// 先检查匿名请求是否被拒绝。端口开放不代表代理可用。
			anon := *u
			anon.User = nil
			req, err := http.NewRequestWithContext(ready, http.MethodGet, "http://127.0.0.1:1/check", nil)
			if err != nil {
				return err
			}
			res, err := routeClient(&anon).Do(req)
			if err == nil {
				res.Body.Close()
				if res.StatusCode != http.StatusProxyAuthRequired {
					return fmt.Errorf("独立测速入口未启用预期的身份验证")
				}
				break
			}
			select {
			case <-done:
				return fmt.Errorf("独立测速内核未能加载节点")
			case <-ready.Done():
				return fmt.Errorf("独立测速启动超时或已取消")
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	// 内核先启用监听器，随后才开始转发。首条线路不承担启动开销。
	select {
	case <-done:
		return fmt.Errorf("独立测速内核已退出")
	case <-ready.Done():
		return fmt.Errorf("独立测速启动超时或已取消")
	case <-time.After(200 * time.Millisecond):
		return run(urls)
	}
}

func routeClient(proxy *url.URL) *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableCompression: true, DisableKeepAlives: true},
		Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func sampleRoute(ctx context.Context, c *http.Client, check, download string) (MihomoDelay, float64) {
	d := MihomoDelay{SampleN: 1, LastSeen: time.Now()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, check, nil)
	if err != nil {
		return d, 0
	}
	start := time.Now()
	res, err := c.Do(req)
	if err != nil {
		return d, 0
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return d, 0
	}
	d.DelayMs = max(1, int(time.Since(start).Milliseconds()))
	d.Available = true
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, download, nil)
	if err != nil {
		return d, 0
	}
	res, err = c.Do(req)
	if err != nil {
		return d, 0
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > sampleSize {
		return d, 0
	}
	start = time.Now()
	n, err := io.Copy(io.Discard, io.LimitReader(res.Body, sampleSize))
	elapsed := time.Since(start).Seconds()
	if err != nil || n != sampleSize || elapsed <= 0 {
		return d, 0
	}
	return d, 1 / elapsed
}

func testRoutes(ctx context.Context, s *State, ips []string, log func(string)) (map[string]float64, map[string]MihomoDelay, error) {
	var nodes []map[string]any
	speeds := map[string]float64{}
	delays := map[string]MihomoDelay{}
	if len(ips) < 1 || len(ips) > 5 {
		return nil, nil, fmt.Errorf("深度测速仅支持 1 到 5 条候选")
	}
	for _, ip := range ips {
		node := DeriveNode(s.Node, ip, candidateName(s, ip), s.Domain)
		if node["type"] != "vless" || node["dialer-proxy"] != nil || node["reality-opts"] != nil {
			return nil, nil, fmt.Errorf("深度测速仅支持独立 VLESS + WS + TLS 节点")
		}
		nodes = append(nodes, node)
	}
	// 串行测量，避免候选之间争夺下载带宽。
	err := withCore(ctx, nodes, func(urls []*url.URL) error {
		for i, u := range urls {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			id := candidateName(s, ips[i])
			d, speed := sampleRoute(ctx, routeClient(u), healthURL, downloadURL)
			d.Name = id
			speeds[id], delays[id] = speed, d
			if !d.Available {
				log(fmt.Sprintf("复测 %d · HTTPS 204 未通过", i+1))
			} else if speed == 0 {
				log(fmt.Sprintf("复测 %d · 下载样本不足，仅采用延迟", i+1))
			}
		}
		return ctx.Err()
	})
	return speeds, delays, err
}
