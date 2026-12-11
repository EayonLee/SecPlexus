# Ingest Go 迁移实施计划

1. 在主仓库备份已跟踪和未跟踪改动，核验远端 main 并从该提交建立 dev。留存 Rust 版行为测试和真实性能基线。
2. 提取 VRL 执行器，复用现有解析边界。实现 Go 子进程客户端、版本握手、取消、超限和故障分类。用原始数值、坏候选、诊断和进程退出验证通信。
3. 按 IAM 的 Gin、result、IAM client、slog、pgx、Goose 和 sqlc 规范迁移 Go 服务。Kafka 用 franz-go，ClickHouse 用官方 Go 客户端的 HTTP/TLS 传输。保留已有发布确认、规则快照和审计事务。
4. 对齐 Ingest Dockerfile、Make、Compose、主配置模板、CI 及供应链扫描。从版本标签构建并发布预编译执行器。宿主机安装到 PATH，镜像内置同源执行器。首次启动和热更新在切换进程前校验版本。Linux 集成、浏览器和 OCSF 校验使用独立的 Linux CI 产物。
5. 复用隔离依赖，覆盖 HTTP/Syslog/Kafka 实收、归档重放、数据库迁移、原文权限、规则工作台和输出校验。相同资源下测试三轮，要求吞吐下降至多 10%、P99 上升至多 15%、峰值内存上升至多 20%。开发分支切换入口、删除旧实现并同步文档。功能和容量同时达标后才能宣布可发布。

## 技术依据

- [Go 官方服务目录结构](https://go.dev/doc/modules/layout#server-project)
- [Gin 路由组](https://pkg.go.dev/github.com/gin-gonic/gin#RouterGroup.Group)
- [官方 VRL](https://github.com/vectordotdev/vrl)
- [Go 子进程与 PATH 查找](https://pkg.go.dev/os/exec#LookPath)
- [Cargo 工作区及锁文件](https://doc.rust-lang.org/cargo/reference/workspaces.html)
- [GitHub Releases 下载包](https://docs.github.com/en/repositories/releasing-projects-on-github/about-releases)
- [Goose](https://github.com/pressly/goose)
- [franz-go](https://github.com/twmb/franz-go) 与 [Kafka 4.2 协调器错误码](https://kafka.apache.org/42/design/protocol/#error-codes)
- [ClickHouse Go 客户端](https://clickhouse.com/docs/integrations/language-clients/go/index)
- [Docker 多阶段构建](https://docs.docker.com/build/building/multi-stage/)

## 已实施的边界

| 责任 | 实现与取舍 |
| --- | --- |
| 服务与路由 | `src/apps/ingest/cmd` 提供运维命令，`internal/bootstrap` 装配依赖、管理生命周期。Gin 只注册一次设备、管理和健康路由，管理请求复用平台的认证、权限、响应和日志组件。 |
| 数据与事务 | `internal/repository/queries` 按业务资源组织 SQL。Goose 保管 PG 台账，sqlc 生成类型。管理事务同步写入审计出箱，提交后再调用 IAM，重投沿用事实 ID 和发生时间。ClickHouse 有自己的迁移、投影、备份和恢复校验。 |
| 接入与解析 | HTTP、Syslog 和源 Kafka 共享 Go 规则映射、候选校验和 Kafka 发布确认。在解析完成时归还 worker 额度；报文和发布的资源预算持续到处理结束。执行失败保留诊断，暂时故障不能确认 Kafka 来源位点。 |
| VRL 与部署 | Go 主进程持有子进程生命周期。IPC 有长度限制、版本握手、编译诊断和取消。Rust 只存在于 `src/packages/rust/{vrl,vrl-runner}`。宿主可使用锁定版本的执行器，镜像内同时包含 Go 服务和执行器。归档进程无需启动执行器。 |
| 旧实现 | 已删除 Rust 服务入口、SQLx 离线缓存和迁移器、旧 Rust 基础库、旧构建及测试入口。正式资产与运行配置没有回退到旧实现的开关。未移植的历史负载方法不能当成本次验收结果。 |

## 验收证据

- 功能基线包括两条内置规则的 28 份真实格式样例。Go 与迁移前 CLI 对照完整预览 JSON，28 份输出逐份一致。另有候选顺序、多事件、整数精度、坏脚本、执行器退出及恢复用例。
- 在隔离的 PostgreSQL 16 上验证空库迁移、重复迁移、未托管表拒绝、规则事务回滚及审计。IAM 与 Ingest 的所有 sqlc 查询均通过真实数据库 PREPARE。
- Redis 限流和观测、HTTP/Syslog/源 Kafka 实收与位点提交、ClickHouse 归档、备份恢复、原文访问和审计均有真实组件回归。在 PostgreSQL 16、Redis 7、Kafka 3.7.2、ClickHouse 26.7.3.19 上实测；另用 CI 锁定的 Kafka 4.2.2 和 ClickHouse 26.8.47.5，从空容器运行全模块集成测试及竞态检测通过。
- Linux/arm64 镜像在非 root、只读、离线条件下通过配置检查及内置规则解析。使用隔离依赖运行了同一镜像的迁移与服务进程，UID 10001 的就绪探针返回 204，SIGTERM 后正常退出。未在其他处理器架构上试运行镜像。
- 容量口径及复现入口见[本轮数据](capacity.md)及[容量验收说明](../../../tests/performance/README.md)。覆盖固定并发下 HTTP 入口直到 Kafka 确认，RSS 包含官方 VRL 子进程。此处不据此推算全协议生产容量。
- 全平台真实组件竞态回归通过。浏览器 21 项端到端用例全部通过，覆盖管理、设备上报、原文权限和审计。
- 本机三轮长样本的中位吞吐为 846.94 请求/秒，P99 为 31.27 ms，两项通过。Go 主进程和 VRL 执行器合计峰值 RSS 为 Rust 基线的 148.5%，超过 120% 的上限。容量门禁保留，发布验收尚未通过。
