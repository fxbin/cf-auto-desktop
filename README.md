# CF Auto Desktop

[![CI](https://github.com/fxbin/cf-auto-desktop/actions/workflows/ci.yml/badge.svg)](https://github.com/fxbin/cf-auto-desktop/actions/workflows/ci.yml)

macOS 菜单栏工具。用自己的 Clash / Mihomo 配置筛选 Cloudflare 接入 IP，保留原节点作为备用线路。应用本身不提供 VPN 出口。

## 开始使用

1. 打开应用，导入原始 YAML。选择直接写在 `proxies` 中的 VLESS + WS + TLS 节点。节点需要有效的 UUID、SNI、WS 路径，并出现在「代理选择」组中。所选节点必须启用证书校验。
2. 点击「生成 Clash 配置」。应用在用户私有目录生成配置，不改写原始 YAML。
3. 点击「下载官方 cfst」或导入可信的 cfst 和同目录的 ip.txt。下载功能查询 [XIU2/CloudflareSpeedTest](https://github.com/XIU2/CloudflareSpeedTest/releases/latest) 的最新发行版，校验 SHA256。扫描才会执行该程序。
4. 先「仅预览」，再「立即扫描并应用」。首次生成时使用历史种子，建议完成扫描后再使用候选池。
5. 点击「复制订阅 URL」，在 Clash Party 导入，在「代理选择」中选「CF动态容灾」。订阅地址包含访问令牌，勿分享。
6. 关闭窗口后，点菜单栏的云朵图标可唤回窗口、启动或停止扫描、复制订阅、退出。也可按 ⌘Q 退出。退出将停止本地订阅服务。

**从旧版升级**时先退出旧实例。启动新版后，使用原始 YAML 再生成一次主配置，再在 Clash Party 中刷新订阅。生成时沿用已有令牌。普通候选更新只需等待本地 Provider 下次拉取。

「登录后在菜单栏启动」只打开菜单栏。「定时扫描并应用」需要手动开启，支持每 3、6、12、24 小时运行，默认间隔 6 小时。旧版默认的勾选状态不会触发新定时器。

## 速度和安全边界

- 先用 cfst 筛选，再检查 TLS 证书及 WebSocket 101，按握手表现、可用的本地 Mihomo 延迟和边缘机房分布选择候选。握手延迟不能代表文件下载带宽。
- 「CF动态测速」通过代理访问 HTTPS 检测地址，要求 HTTP 204，切换容差 50 毫秒。「CF动态容灾」依次使用测速组和原节点。空候选池指定原节点兜底。该顺序依据 [Mihomo 的策略组解析实现](https://github.com/MetaCubeX/mihomo/blob/Meta/adapter/outboundgroup/parser.go)。
- 本地订阅每 60 秒更新候选。应用每 60 秒检查候选池，连续两轮失败的候选会被移除，至少保留一个。扫描合格候选少于两个时保留旧池。「回滚候选池」可交换当前与上一次备份。
- 服务只监听 127.0.0.1:17653，使用随机令牌。配置和凭据保存在 `~/Library/Application Support/CF Auto Desktop/`，文件权限 0600。仅从回环 IP 读取 Mihomo 延迟，禁止跟随控制接口的重定向。
- 保留原配置的 DNS 和分流规则，包括已有的 DIRECT。没有全局断网保护。可按需审查 [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) 的规则，应用不会自动订阅第三方规则或公共节点。

## 构建和测试

需要 macOS 13+、Xcode Command Line Tools 和 [Go 1.27.5](https://go.dev/dl/)。使用系统 AppKit，不需要 Wails 或 Node。应用包采用本地临时签名，未经 Apple 公证。

```bash
./build.sh dev          # 运行开发版本
./build.sh              # 本机架构
./build.sh universal    # Intel 和 Apple Silicon
open "build/bin/CF Auto Desktop.app"

go vet ./...
go test -race ./...
go test ./internal/engine -run '^$' -bench CandidateHistory -benchmem -count=3
```

基准测试使用同一组 30 条模拟候选、同一文件系统和同一原子写入流程。individual 逐条读写，batch 整批提交。该测试不访问外网。模块说明见 [AGENTS.md](AGENTS.md) 和 [引擎说明](internal/engine/AGENTS.md)。
