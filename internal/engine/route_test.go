/**
 * [INPUT]: 回环 HTTP 服务和可选的本机 Mihomo 内核
 * [OUTPUT]: 验证代理隔离、测速流量上限和历史关联
 * [POS]: 离线测试，不访问用户节点和公网
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestIsolatedCore(t *testing.T) {
	if os.Getenv("TEST_MIHOMO") != "1" {
		t.Skip("按需测试本机 Mihomo")
	}
	trust := &tls.Config{RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS12}
	var nodes []map[string]any
	for i := range 2 {
		// 只转发到本机 TLS 测试服务。完整交换 CONNECT 和 HTTPS，
		// 避免模拟代理在请求头尚未读完时关连接。
		target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(204 + i)
		}))
		defer target.Close()
		trust.RootCAs.AddCert(target.Certificate())
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect {
				http.Error(w, "CONNECT only", 400)
				return
			}
			upstream, err := net.DialTimeout("tcp", target.Listener.Addr().String(), time.Second)
			if err != nil {
				http.Error(w, "local server", 502)
				return
			}
			defer upstream.Close()
			client, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer client.Close()
			client.SetDeadline(time.Now().Add(5 * time.Second))
			upstream.SetDeadline(time.Now().Add(5 * time.Second))
			fmt.Fprint(rw, "HTTP/1.1 200 OK\r\n\r\n")
			rw.Flush()
			go func() { _, _ = io.Copy(upstream, rw.Reader) }()
			_, _ = io.Copy(client, upstream)
		}))
		defer server.Close()
		u, _ := url.Parse(server.URL)
		nodes = append(nodes, map[string]any{"name": fmt.Sprintf("node%d", i), "type": "http", "server": "127.0.0.1", "port": u.Port()})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	err := withCore(ctx, nodes, func(urls []*url.URL) error {
		for i, u := range urls {
			anon := *u
			anon.User = nil
			res, err := routeClient(&anon).Get("http://127.0.0.1:1/check")
			if err != nil {
				return fmt.Errorf("本地鉴权测试失败")
			}
			res.Body.Close()
			if res.StatusCode != 407 {
				return fmt.Errorf("未拒绝无凭据请求 %d", res.StatusCode)
			}
			client := routeClient(u)
			client.Transport.(*http.Transport).TLSClientConfig = trust.Clone()
			res, err = client.Get("https://127.0.0.1:1/check")
			if err != nil {
				return fmt.Errorf("代理 %d 无响应 %w", i, err)
			}
			res.Body.Close()
			if res.StatusCode != 204+i {
				return fmt.Errorf("代理 %d 错误响应 %d", i, res.StatusCode)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRouteSample(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/check" {
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/data" {
			w.Write(make([]byte, sampleSize))
			return
		}
		http.Error(w, "unavailable", 503)
	}))
	defer srv.Close()
	d, speed := sampleRoute(t.Context(), srv.Client(), srv.URL+"/check", srv.URL+"/data")
	if !d.Available || speed <= 0 || d.DelayMs < 1 {
		t.Fatal(d, speed)
	}
	d, speed = sampleRoute(t.Context(), srv.Client(), srv.URL, srv.URL+"/data")
	if d.Available || speed != 0 {
		t.Fatal("错误接受非 204 响应")
	}
	d, speed = sampleRoute(t.Context(), srv.Client(), srv.URL+"/check", srv.URL)
	if !d.Available || speed != 0 {
		t.Fatal("错误计入不完整下载")
	}
}

func TestControllerSamples(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/proxies" {
			json.NewEncoder(w).Encode(map[string]any{"proxies": map[string]any{
				Chooser: map[string]string{"now": Fallback}, Fallback: map[string]string{"now": Auto}, Auto: map[string]string{"now": "CF-DYN-good"},
				"CF-DYN-good": map[string]any{"history": []any{map[string]any{"time": time.Now(), "delay": 100}}},
				"CF-DYN-old":  map[string]any{"history": []any{map[string]any{"time": time.Now().Add(-time.Hour), "delay": 18}}},
			}})
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/CF-DYN-good/delay") || r.URL.Query().Get("expected") != "204" || r.URL.Query().Get("url") != healthURL {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"delay":98}`)
	}))
	defer srv.Close()
	mc := &MihomoClient{BaseURL: srv.URL, Timeout: time.Second, Secret: "fixture"}
	d, current, err := mc.snapshot(t.Context())
	if err != nil || current != "CF-DYN-good" || d[current].DelayMs != 100 || d["CF-DYN-old"].SampleN != 0 {
		t.Fatal(d, current, err)
	}
	if ms, err := mc.measure(t.Context(), current); err != nil || ms != 98 {
		t.Fatal(ms, err)
	}
}
