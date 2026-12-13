/**
 * [INPUT]: 临时目录和模拟探测结果
 * [OUTPUT]: 对比逐条和整批落盘，验证取消和订阅端口释放
 * [POS]: 常驻模式性能与并发回归测试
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
	"testing"
	"time"
)

func TestStopBroadcast(t *testing.T) {
	s := NewStopEvent()
	ch := s.C()
	for range 1000 {
		if ch != s.C() || s.IsSet() {
			t.Fatal("等待者应复用同一通知通道")
		}
	}
	s.Set()
	s.Set()
	select {
	case <-ch:
	default:
		t.Fatal("取消必须立即通知已有等待者")
	}
}

func TestBatchHistory(t *testing.T) {
	wd := t.TempDir()
	const ip = "192.0.2.1"
	UpdateMetaFromProbe(wd, ip, true, 80)
	results := []CandidateResult{{IP: ip}, {IP: "192.0.2.2", ProtoOK: true}}
	for _, preview := range []bool{true, false} {
		m, err := mergeProbes(wd, results, nil, nil, preview)
		if err != nil || m[ip].FailCount != 1 || m[ip].LastMihomoMs != 80 || !m["192.0.2.2"].LastProbeOK {
			t.Fatalf("历史合并失败 %v %v", m, err)
		}
		if LoadCandidateMeta(wd)[ip].LastProbeOK != preview {
			t.Fatal("预览写入或正式更新未提交")
		}
	}
}

func TestCancelChild(t *testing.T) {
	wd := t.TempDir()
	if err := SaveState(wd, &State{}); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"ip.txt": "192.0.2.1", "cfst": "#!/bin/sh\nexec /bin/sleep 8\n"} {
		if err := os.WriteFile(filepath.Join(wd, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	stop := NewStopEvent()
	start := time.Now()
	_, err := DoScan(wd, stop, func(string) { stop.Set() }, true, filepath.Join(wd, "cfst"), "", "")
	if err == nil || err.Error() != "已取消扫描，原节点池不变" || time.Since(start) > 3*time.Second {
		t.Fatalf("子进程取消失败 %v", err)
	}
}

func BenchmarkCandidateHistory(b *testing.B) {
	results := make([]CandidateResult, 30)
	for i := range results {
		results[i] = CandidateResult{IP: fmt.Sprintf("192.0.2.%d", i+1), ProtoOK: true}
	}
	for _, mode := range []string{"individual", "batch"} {
		b.Run(mode, func(b *testing.B) {
			wd := b.TempDir()
			if _, err := mergeProbes(wd, results, nil, nil, false); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if mode == "individual" {
					for _, r := range results {
						UpdateMetaFromProbe(wd, r.IP, r.ProtoOK, 0)
					}
					_ = LoadCandidateMeta(wd)
				} else if _, err := mergeProbes(wd, results, nil, nil, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestProviderLifecycle(t *testing.T) {
	wd := t.TempDir()
	if err := SaveState(wd, &State{Token: "fixture"}); err != nil {
		t.Fatal(err)
	}
	server := NewProviderServer(wd)
	if err := server.listen(0); err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	addr := server.srv.Addr
	_, port, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(port)
	other := NewProviderServer(wd)
	defer other.Stop()
	if err := other.listen(n); err == nil {
		t.Fatal("端口冲突应同步返回")
	}
	for _, body := range []string{"first", "updated"} {
		if err := AtomicWrite(filepath.Join(wd, "cf-proxies.yaml"), body); err != nil {
			t.Fatal(err)
		}
		for _, token := range []string{"wrong", "fixture"} {
			res, err := http.Get("http://" + addr + "/" + token + "/cf-proxies.yaml")
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if token == "wrong" && res.StatusCode != 404 {
				t.Fatal("错误令牌未拒绝")
			}
			if token == "fixture" && (res.StatusCode != 200 || string(data) != body || res.Header.Get("Cache-Control") != "private, no-store") {
				t.Fatal("订阅内容错误")
			}
		}
	}
	server.Stop()
	if err := other.listen(n); err != nil {
		t.Fatal("端口未释放", err)
	}
}
