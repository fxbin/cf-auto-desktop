/**
 * [INPUT]: 本地配置文件与随机令牌
 * [OUTPUT]: 在回环地址提供订阅和候选池
 * [POS]: 向本机客户端发布已生成的配置
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// ProviderServer 只绑 127.0.0.1，随机 token URL；对应 Python ProviderServer。
//
// 端点：
//
//	GET /<token>/cf-proxies.yaml    → 动态候选池（供 proxy-providers 每 60s 拉取）
//	GET /<token>/clash-auto.yaml    → 完整外壳（供 Clash Party 以「订阅 URL」导入）
//	GET /<token>/clash-auto.yml     → 别名
type ProviderServer struct {
	workdir string
	srv     *http.Server
	mu      sync.Mutex
}

// NewProviderServer 构造。
func NewProviderServer(workdir string) *ProviderServer {
	return &ProviderServer{workdir: workdir}
}

// Start 同步绑定本机端口，监听成功后再后台服务。
func (p *ProviderServer) Start() error {
	return p.listen(Port)
}

func (p *ProviderServer) listen(port int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil {
		return nil
	}
	state, err := LoadState(p.workdir, true)
	if err != nil {
		return err
	}
	token := state.Token
	if token == "" {
		return fmt.Errorf("订阅令牌为空，请重新生成配置")
	}

	routes := map[string]string{
		"/" + token + "/cf-proxies.yaml": filepath.Join(p.workdir, "cf-proxies.yaml"),
		"/" + token + "/clash-auto.yaml": filepath.Join(p.workdir, "clash-auto.yaml"),
		"/" + token + "/clash-auto.yml":  filepath.Join(p.workdir, "clash-auto.yaml"),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		target, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(target)
		if err != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, f)
	})

	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second,
		Addr:    fmt.Sprintf("127.0.0.1:%d", port),
		Handler: mux,
	}
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	srv.Addr = listener.Addr().String()
	p.srv = srv
	go srv.Serve(listener)
	return nil
}

// Stop 停止服务。
func (p *ProviderServer) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil {
		_ = p.srv.Close()
		p.srv = nil
	}
}

// ProviderURLs 给 UI 用的三条 URL（含 token）。
func ProviderURLs(workdir string) (map[string]string, error) {
	state, err := LoadState(workdir, false)
	if err != nil || state == nil {
		return nil, err
	}
	base := fmt.Sprintf("http://127.0.0.1:%d/%s", Port, state.Token)
	return map[string]string{
		"candidates": base + "/cf-proxies.yaml",
		"config":     base + "/clash-auto.yaml",
		"base":       base,
	}, nil
}
