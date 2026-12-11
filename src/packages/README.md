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
| [配置展开样例](contracts/config-expansion.fixture.json) | 平台 | Go 共享加载器核对未设值、显式空值和字面凭据。 |
| [HTTP 结果码](contracts/error-codes.json) | 平台 | Go 和 Web 由同一目录生成。 |
| [HTTP 响应样例](contracts/http-result.fixture.json) | 平台 | 共享 HTTP 结果适配核对创建成功和字段校验错误的状态、正文及请求标识。 |
| [权限目录](../apps/iam/internal/authorization/permissions.json) | IAM | Go 和 Web 共享动作标识。服务启动校验所需动作。 |
| [服务 HTTP](../apps/iam/schema/service/openapi.yaml) | IAM | Go 客户端用同一组授权、审计与权限目录样例。 |
| [IAM Redis 键](../apps/iam/schema/redis-keys.json) 与 [Ingest Redis 键](../apps/ingest/schema/redis-keys.json) | 各业务模块 | 键模板和过期语义从业务定义派生，应用与测试沿用生成入口。连接配置归共享 Redis 客户端。 |
| [Ingest 协议](../apps/ingest/schema/input-protocols.json)、[Kafka 资源](../apps/ingest/schema/kafka-resources.json) 与 [Event 目录](../apps/ingest/schema/events/event-contract.json) | Ingest | Web、Go、测试工具或 DDL 按实际使用接入生成与漂移校验。 |

从根目录运行 `pnpm catalogs:generate` 更新生成文件，`pnpm catalogs:check` 验证同步。绑定路径在 [generated-catalogs.json](generated-catalogs.json) 登记。

## VRL 引擎与执行器

[spx-vrl](rust/vrl) 使用 [Vector Remap Language](https://github.com/vectordotdev/vrl) 的编译器和运行时，提供带位置的编译诊断和执行限额。[spx-vrl-runner](rust/vrl-runner) 将其封装为本地 `ingest-vrl` 命令。两个 crate 共用 [Cargo 工作区](rust/Cargo.toml)、[锁文件](rust/Cargo.lock)和[工具链](rust/rust-toolchain.toml)。构建由发布工作流、CI 和 Ingest 镜像负责。源码开发使用安装在 PATH 上的版本化下载包，见 [Ingest 安装说明](../apps/ingest/README.md#本地-vrl-执行器)。

Ingest 通过[本地执行器客户端](../apps/ingest/internal/connection/vrl)校验规则、预览和解析设备日志。执行器处理脚本和报文，业务权限、数据库连接、事件标准化和归档由 Go 服务负责。
