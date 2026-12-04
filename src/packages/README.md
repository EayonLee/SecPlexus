# 共享实现

这里只放当前实际共用的能力；业务规则、模块私表和单模块实现留在所属应用，不建设万能工具包或依赖容器。

| Go 包 | 职责 |
|---|---|
| [result](go/result/result.go) | 统一成功/失败响应，自动采用登记的 code、message 和 HTTP 状态 |
| [httpx](go/httpx/gin.go) | 基于 Gin 的请求绑定、JSON 解码与输入校验 |
| [httpx/middleware](go/httpx/middleware/gin.go) | 请求标识、异常恢复和访问日志，保留流式能力 |
| [configuration](go/configuration/load.go) | YAML 标量环境占位展开，不建立连接 |
| [logging](go/logging/logging.go) | 结构化日志、请求上下文、安全错误诊断及可选轮转文件 |
| [postgresql](go/postgresql/config.go) | PostgreSQL 主机、端口、凭据及 SSL 模式，驱动 DSN 构造与校验和 pgx 慢查询、失败查询诊断。Go 应用在各自的启动入口装配连接池 |
| [redis](go/redis/open.go) | Redis 连接配置、超时、建连和 Ping 检查；认证、超时等失败原因可由启动入口安全输出 |
| [redis/key](go/redis/key/iam.go) | IAM 登录限流使用的来源与账号键模板，集成测试按相同模板清理自有数据 |
| [iamclient](go/iamclient/client.go) | 通过内部协议验证原始身份与权限，不读取 IAM 私表 |

## 跨语言契约

| 定义 | 所有者 | 消费端与校验 |
| --- | --- | --- |
| [配置展开样例](contracts/config-expansion.fixture.json) | 平台 | Go 与 Rust 核对未设值、显式空值和字面凭据。 |
| [HTTP 结果码](contracts/error-codes.json) | 平台 | Go、Rust 和 Web 由同一目录生成。 |
| [HTTP 响应样例](contracts/http-result.fixture.json) | 平台 | Go 与 Rust 的原生 HTTP 适配共同验证创建成功和字段校验错误的状态、正文及请求标识。 |
| [权限目录](../apps/iam/internal/authorization/permissions.json) | IAM | Go、Rust 和 Web 共享动作标识。服务启动校验所需动作。 |
| [服务 HTTP](../apps/iam/schema/service/openapi.yaml) | IAM | Go、Rust 客户端用同一组授权、审计与权限目录样例。 |
| [IAM Redis 键](../apps/iam/schema/redis-keys.json) 与 [Ingest Redis 键](../apps/ingest/schema/redis-keys.json) | 各业务模块 | 键模板和过期语义从业务定义派生，应用与测试沿用生成入口。连接配置归各语言共享客户端。 |
| [Ingest 协议](../apps/ingest/schema/input-protocols.json)、[Kafka 资源](../apps/ingest/schema/kafka-resources.json) 与 [Event 目录](../apps/ingest/schema/events/event-contract.json) | Ingest | Web、Rust、测试工具或 DDL 按实际使用接入生成与漂移校验。 |

从根目录运行 `pnpm catalogs:generate` 更新生成文件，`pnpm catalogs:check` 验证同步。绑定路径在 [generated-catalogs.json](generated-catalogs.json) 登记。

## Rust crate

| Crate | 职责 | 当前调用方 |
|---|---|---|
| [spx-config](rust/config/src/lib.rs) | 先解析 YAML，再按标量展开 `${SPX_NAME-default}`。未设置使用默认值，`${SPX_NAME:-default}` 同时为空值提供默认值。 | Ingest |
| [spx-logging](rust/logging/src/lib.rs) | tracing JSON、标准输出和有界后台文件输出，提供大小轮转、保留期、数量限制和 gzip。 | Ingest 接入与归档进程 |
| [spx-http](rust/http/src/lib.rs) | 以[公共结果目录](contracts/error-codes.json)生成 Rust 结果码。提供通用 JSON 结构和可选 Axum 适配。 | Ingest HTTP、IAM 客户端；Go 和 Web 使用同源目录 |
| [spx-connections](rust/connections/src/lib.rs) | 可按 feature 启用 SQLx、redis-rs、rdkafka 和 ClickHouse 原生连接、认证、TLS。PG 会话固定 UTC。 | Ingest 接入与归档进程 |
| [spx-vrl](rust/vrl/src/lib.rs) | 通过官方 VRL 编译器与运行时执行脚本，提供 UTF-16 编译诊断、调用方指定的函数集合与协作式运行期限。 | Ingest 的规则检查、管理预览和在线执行 |
| [spx-iam-client](rust/iam-client/src/lib.rs) | 调用 IAM 授权和审计接口，转交原始会话、来源和请求方法，校验响应协议。 | Ingest 管理 API 和审计投递器 |

Rust 应用和共享 crate 加入根 [Cargo workspace](../../Cargo.toml)，使用同一份工具链与锁文件。新服务在自己的 Cargo 清单里声明所需的路径依赖。共享 crate 依赖公开协议和上游库。各服务拥有权限动作、业务 SQL、事务、表、主题、消费者组和 Redis 键。连接 crate 提供上游驱动及传输设置。

[Cargo Workspace 官方指南](https://doc.rust-lang.org/cargo/reference/workspaces.html) · [Vector Remap Language](https://github.com/vectordotdev/vrl) · [IAM 服务协议](../apps/iam/README.md)
