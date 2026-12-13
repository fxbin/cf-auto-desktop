/**
 * [INPUT]: 本轮握手样本、代理测量和上轮历史
 * [OUTPUT]: 计算质量分，优先保留表现接近的在用线路
 * [POS]: 在扫描发布前筛选候选，不切换代理
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// 延迟单位为毫秒，速度单位为 MiB/s。零表示未取得代理样本。
type Quality struct {
	Success int
	P50     int
	P90     int
	Proxy   int
	Speed   float64
	Score   int
	PoP     string
}

type scored struct {
	ip, pop  string
	med      float64
	quality  Quality
	priority int
}

func qualityOf(r CandidateResult, delay MihomoDelay, speed float64, h CandidateMetaEntry) Quality {
	q := Quality{PoP: r.PoP, P50: int(math.Round(1000 * r.Median)), P90: int(math.Round(1000 * r.P90)), Speed: speed}
	rate := float64(r.Success) / float64(max(1, r.Attempts))
	q.Success = int(math.Round(rate * 100))
	// 无代理样本时只用握手延迟估算排序，界面保留空值。
	latency := 1 / (1 + r.Median/0.25)
	if delay.SampleN > 0 {
		latency = 0
		if delay.DelayMs > 0 {
			q.Proxy = delay.DelayMs
			latency = 1 / (1 + float64(q.Proxy)/250)
		}
	}
	jitter := math.Max(0, r.P90-r.Median)
	stability := 0.5
	if h.Rounds > 0 && time.Since(time.Unix(h.LastValidated, 0)) <= MetaTTL {
		stability = 0.5 + (h.Stability-0.5)*TimeDecayFactor(h.LastValidated)
	}
	bandwidth := 0.5
	if speed > 0 {
		bandwidth = speed / (speed + 4)
	}
	q.Score = int(math.Round(30*rate + 25*latency + 20/(1+jitter/0.08+r.P90) + 15*bandwidth + 10*stability))
	return q
}

func rank(results []CandidateResult, names map[string]string, delays map[string]MihomoDelay, speeds map[string]float64, history CandidateMetaMap, current string) []scored {
	var out []scored
	for _, r := range results {
		if !r.ProtoOK || !r.HasMedian || r.Median > 3.5 || r.Success*2 <= r.Attempts {
			continue
		}
		name := names[r.IP]
		h := history[r.IP]
		if h.Identity != name {
			h = CandidateMetaEntry{}
		}
		q := qualityOf(r, delays[name], speeds[name], h)
		priority := q.Score
		if current != "" && name == current && q.Success == 100 && (delays[name].SampleN == 0 || q.Proxy > 0) {
			priority += 5
		}
		out = append(out, scored{ip: r.IP, pop: r.PoP, med: r.Median, quality: q, priority: priority})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].priority != out[j].priority {
			return out[i].priority > out[j].priority
		}
		return out[i].med < out[j].med
	})
	return out
}

func (q Quality) Summary() string {
	speed := "未测"
	if q.Speed > 0 {
		speed = fmt.Sprintf("%.2f MiB/s", q.Speed)
	}
	return fmt.Sprintf("%s · %d 分 · 成功 %d%% · P50/P90 %d/%d ms · 代理 %s · 下载 %s", orDash(q.PoP), q.Score, q.Success, q.P50, q.P90, FormatDelayMs(q.Proxy), speed)
}

// 仅给出可观察的异常，单次测试不能定位具体故障设备。
func (q Quality) Diagnosis() string {
	switch {
	case q.Success < 100:
		return "握手出现失败，建议复测当前接入网络"
	case q.P90-q.P50 >= 100:
		return "握手波动较大，建议比较其他接入线路"
	case q.P50 > 350:
		return "接入握手偏慢，优先检查本地网络与接入点"
	case q.Proxy > q.P50+400:
		return "代理请求明显慢于握手，建议复查出口和目标站链路"
	case q.Speed > 0 && q.Speed < 1:
		return "短下载低于 1 MiB/s，建议换时段复测"
	case q.Proxy == 0:
		return "缺少代理样本，当前只能判断接入握手表现"
	default:
		return "本轮未发现明显延迟异常"
	}
}
