# workflows/
> L2 | Parent: ../../AGENTS.md

- `ci.yml` 运行 Go 竞态测试、原生构建与敏感串检查。用 ditto 保留应用执行权限并上传 ZIP。
- `release.yml` 运行测试，按架构压缩应用并生成校验值。推送版本标签时发布。

[PROTOCOL]: Update this header on change, then check AGENTS.md
