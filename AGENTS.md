# CF Auto Desktop

macOS 菜单栏应用。Go 1.27.5 + AppKit + go.yaml.in/yaml/v4 v4.0.0。

- `main.go` 在系统主线程启动 AppKit，桥接界面事件。
- `app.go` 协调偏好、订阅服务、任务与退出。
- `app_test.go` 验证定时器、偏好与退出通知。
- `desktop_darwin.m` 创建菜单栏和按需加载的设置窗口。
- `internal/engine/` 负责配置、订阅、候选验证和持久化。
- `build/` 保存图标与 macOS 应用清单。
- `build.sh` 编译单架构或通用应用包。
- `install.sh` 安装应用并按需启用登录启动。
- `.github/workflows/` 运行回归测试、构建和发布。

界面只在主线程更新。不要把令牌和节点凭据写入日志。
测试使用临时目录。勿占用用户的订阅端口。
