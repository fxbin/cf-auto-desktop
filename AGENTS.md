# CF Auto Desktop

macOS 菜单栏应用。Go 1.27.5 + AppKit + go.yaml.in/yaml/v4 v4.0.0。

- `main.go` 在系统主线程启动 AppKit，桥接界面事件。
- `app.go` 协调订阅、手动和自适应扫描、质量报告与退出。
- `app_test.go` 验证定时器、自适应限频、偏好与退出通知。
- `desktop_darwin.m` 展示实时质量和检查报告，转发系统网络与唤醒通知。
- `internal/engine/` 负责配置、订阅、链路测量、质量评分、诊断和持久化。
- `build/` 保存图标与 macOS 应用清单。
- `build.sh` 编译单架构或通用应用包。
- `install.sh` 安装应用并按需启用登录启动。
- `.github/workflows/` 运行回归测试、构建和发布。

界面只在主线程更新。不要把令牌和节点凭据写入日志。
测试使用临时目录。勿占用用户的订阅端口。
