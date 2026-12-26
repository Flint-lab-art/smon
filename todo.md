# TODO

按依赖顺序推进。每项完成后运行 `go build ./...` 和 `go vet ./...`；任一失败，先修复当前项，不进入下一项。随后运行对应包测试并更新本文件。

## 进度

- [x] `internal/config`: 实现加载、环境变量展开、校验、密钥文件读取和静默时段解析；添加 YAML、环境变量和无效 cron 测试。`go test ./internal/config` 已通过。
- [x] `internal/notifier`: Bark HTTP 请求、静默时段、请求去重、重试和测试推送；HTTP 测试覆盖请求参数、静默、去重。
- [x] `internal/dockerutil`: Docker 客户端初始化、容器 inspect/list/stop/start，并处理 NotFound 和冲突。
- [x] `internal/monitor`: CPU/内存/IO 采样、阈值去抖、容器健康与重启告警。
- [x] `internal/backup` 步骤：volume、host command、exec_before_stop 已分流执行，支持 gzip/zstd、失败清理和原子改名；command/清理路径有测试。
- [x] `internal/backup`: cron、手动触发、串行 runner、容器快照/恢复、健康等待、通知和保留策略已实现。
- [x] `cmd/smon`: `run`、`backup run/list`、`notify test` 与 SIGINT/SIGTERM 优雅退出、SIGHUP 配置重载已实现。
- [x] 全量基础验证：`go test ./...`、`go build ./...`、`go vet ./...` 通过。
- [x] 构建模式：`make build-dev` 生成 `bin/smon-dev` 并输出备份阶段日志；`make build` / `make build-release` 生成静默控制台的 `bin/smon`。手动备份错误会传回 CLI 并返回非零状态。
- [x] 备份产物分到 `compose-app-data/` 与 `postgres-data/` 两个平铺目录；配置 `keep_last: 7` 后分别保留每类最近 7 个文件。

## 已知实现注意点

- `config.Validate` 当前只检查 CPU/内存阈值边界、job 名称、cron、容器 stop/start 关系和步骤非空；尚未覆盖字段完整性、阈值关系及步骤类型。
- `QuietHoursRange` 不支持跨午夜时段，且目前只拒绝相同起止时间。
- Docker 状态机尚未通过模拟 Docker API 做集成测试；步骤测试当前覆盖 host command 的 gzip 内容和失败清理，以及 volume 参数校验。
