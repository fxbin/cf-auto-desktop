/**
 * [INPUT]: 用户主目录与运行平台
 * [OUTPUT]: 定义存储位置、扫描预设和下载白名单
 * [POS]: 统一桌面端和引擎的配置约定
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
// Package engine 负责订阅配置、候选探测与本地持久化。
// 下载流程只安装 cfst。扫描流程负责启动和取消 cfst。
package engine

import (
	"os"
	"path/filepath"
	"regexp"
)

const (
	healthURL = "https://www.gstatic.com/generate_204"
	AppName   = "CF Auto Desktop"
	Provider  = "cf-dynamic-local"
	Port      = 17653
	Auto      = "CF动态测速"
	Fallback  = "CF动态容灾"
	Chooser   = "代理选择"
	TokenSize = 24 // 随机 token 字节数（URL-safe base64 后约 32 字符）
)

// Seeds 仅历史种子，使用前需重新验证。
var Seeds = []string{"172.64.153.119", "104.19.155.174"}

// IntervalChoices 扫描间隔可选小时数。
var IntervalChoices = []int{3, 6, 12, 24}

// ScanPreset 描述一次扫描的资源配额（对应 Python SCAN_PRESETS）。
// PerfRepeat 是协议通过后的性能采样次数；协议本身固定 1 次探测（确定性）。
type ScanPreset struct {
	PerfRepeat    int // 协议通过后再测的次数（P50/P90 样本）
	MaxCandidates int
	Keep          int
	Workers       int
	CfstN         int
	CfstT         int
	CfstTL        int
}

var ScanPresets = map[string]ScanPreset{
	"standard": {PerfRepeat: 3, MaxCandidates: 30, Keep: 5, Workers: 6, CfstN: 80, CfstT: 4, CfstTL: 300},
	"light":    {PerfRepeat: 2, MaxCandidates: 12, Keep: 3, Workers: 3, CfstN: 30, CfstT: 3, CfstTL: 200},
}

// CloudflareSpeedTest 官方下载硬约束。
const (
	CfstRepoOwner  = "XIU2"
	CfstRepoName   = "CloudflareSpeedTest"
	CfstReleaseAPI = "https://api.github.com/repos/" + CfstRepoOwner + "/" + CfstRepoName + "/releases/latest"
	CfstExpectedUA = "CF-Auto-Desktop/1 (+local; personal use)"
)

// CfstAllowedHosts 域名白名单：严格 https + 精确匹配（拒绝 github.com.evil.com 等）。
var CfstAllowedHosts = map[string]bool{
	"github.com":                           true,
	"api.github.com":                       true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
}

// AppHome 返回 `~/Library/Application Support/CF Auto Desktop`。
// 与 Python 版路径一致，保证无缝迁移。
func AppHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", AppName), nil
}

var domainRe = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
