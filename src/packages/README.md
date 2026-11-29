# 共享实现

这里只放当前实际共用的能力；业务规则、模块私表和单模块实现留在所属应用，不建设万能工具包或依赖容器。

| Go 包 | 职责 |
|---|---|
| [result](go/result/result.go) | 统一成功/失败响应，自动采用登记的 code、message 和 HTTP 状态 |
| [httpx](go/httpx/gin.go) | 基于 Gin 的请求绑定、JSON 解码与输入校验 |
| [httpx/middleware](go/httpx/middleware/gin.go) | 请求标识、异常恢复和访问日志，保留流式能力 |
| [configuration](go/configuration/load.go) | YAML 标量环境占位展开，不建立连接 |
| [logging](go/logging/logging.go) | 结构化日志、请求上下文、安全错误诊断及可选轮转文件 |
| [postgresql](go/postgresql/config.go) | PostgreSQL 主机、端口、凭据及 SSL 模式，驱动 DSN 构造与校验和 pgx 慢查询、失败查询诊断。IAM 和 Ingest 在各自的建池入口装配 |
| [redis](go/redis/open.go) | Redis 连接配置、超时、建连和 Ping 检查；认证、超时等失败原因可由启动入口安全输出 |
| [redis/key](go/redis/key/iam.go) | IAM 登录限流使用的来源与账号键模板，集成测试按相同模板清理自有数据 |
| [iamclient](go/iamclient/client.go) | 通过内部协议验证原始身份与权限，不读取 IAM 私表 |

ClickHouse 和 Kafka 的部署连接选项在[根环境模板](../../.env.example)统一配置。目前使用这两个依赖的 Go 应用只有 Ingest。维护连接参数看 [Ingest 协议配置](../apps/ingest/internal/connection)，维护事件查询、写入和结构校验看[事件仓储](../apps/ingest/internal/repository/event)。

共享包可以依赖公开 contracts，不依赖 apps 的私有实现。配置只负责解析和校验；各模块 bootstrap 持有连接创建和关闭职责。其他语言按公共协议实现各自客户端，不提前建立尚不存在的共享库。
