/**
 * [INPUT]: 用户私有目录与 JSON 编码
 * [OUTPUT]: 原子读写偏好、扫描摘要和节点凭据
 * [POS]: 统一引擎与桌面端的持久化接口
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// 偏好更新串行读改写。候选池的检查和替换共用一把锁。
var prefsMu, poolMu sync.Mutex

// Prefs 用户偏好 / 状态（对应 Python prefs.json）。
type Prefs struct {
	Cfst            string   `json:"cfst"`
	EveryHours      int      `json:"every_hours"`
	AutoScan        bool     `json:"auto_scan"`
	ScheduleEnabled bool     `json:"schedule_enabled,omitempty"` // 旧版默认 auto_scan 为真，但没有运行定时器
	DeepTest        bool     `json:"deep_test,omitempty"`
	StrictMode      bool     `json:"strict_mode,omitempty"`
	ScanMode        string   `json:"scan_mode"`
	LastAttempt     float64  `json:"last_attempt"`
	LastSuccess     float64  `json:"last_success"`
	History         []string `json:"quality_history,omitempty"`
	LastStatus      string   `json:"last_status"`
	LastYamlPath    string   `json:"last_yaml_path,omitempty"` // 最近导入但未必已生成
	LastNodes       []string `json:"last_nodes,omitempty"`     // 最近 YAML 的节点名
}

// State 生成配置时保存的凭据（对应 Python state.json）。
// 含真实 UUID、SNI 域名、WebSocket 路径、Provider 随机 token。
// 额外持久化 YamlPath / NodeNames，保证重启后 UI 可恢复。
type State struct {
	Node      map[string]any `json:"node"`
	Domain    string         `json:"domain"`
	Path      string         `json:"path"`
	Token     string         `json:"token"`
	NodeName  string         `json:"node_name"`
	YamlPath  string         `json:"yaml_path,omitempty"`  // 原始 Clash YAML 绝对路径
	NodeNames []string       `json:"node_names,omitempty"` // 该 YAML 里的可选节点名
}

// AtomicWrite 原子写文本，权限 0600（对应 Python atomic_write）。
func AtomicWrite(path, text string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stage-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(tmpName) // no-op after rename
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.WriteString(text); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ReadPrefs 读取用户偏好；缺文件返回默认值。
func ReadPrefs(workdir string) (Prefs, error) {
	p := Prefs{
		Cfst:       "",
		EveryHours: 6,
		AutoScan:   true,
		ScanMode:   "standard",
		LastStatus: "尚未扫描",
	}
	data, err := os.ReadFile(filepath.Join(workdir, "prefs.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return p, nil
		}
		return p, err
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	// 补齐默认值（防止旧 prefs.json 缺字段）
	if p.EveryHours == 0 {
		p.EveryHours = 6
	}
	if p.ScanMode == "" {
		p.ScanMode = "standard"
	}
	return p, nil
}

// UpdatePrefs 局部更新偏好（未传字段保留原值）。
func UpdatePrefs(workdir string, mutate func(*Prefs)) error {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	p, err := ReadPrefs(workdir)
	if err != nil {
		return err
	}
	mutate(&p)
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(workdir, "prefs.json"), string(data))
}

// LoadState 读取 state.json。required=false 时缺失返回 nil 而非报错。
func LoadState(workdir string, required bool) (*State, error) {
	path := filepath.Join(workdir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if required {
				return nil, fmt.Errorf("请先导入原始 YAML")
			}
			return nil, nil
		}
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// SaveState 写 state.json（0600）。
func SaveState(workdir string, s *State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(workdir, "state.json"), string(data))
}

// NewToken 生成 URL-safe 随机 token（24 字节 → 32 字符）。
func NewToken() (string, error) {
	buf := make([]byte, TokenSize)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
