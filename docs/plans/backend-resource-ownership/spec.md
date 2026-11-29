# IAM、Ingest 与 Console 的业务归属和契约

已实施，验证结果见[实施记录](plan.md#验证记录)。本需求承接[解析规则命名](../parsing-rule-naming/spec.md)。前一项负责确定 Parsing Rule 在存储、接口和产品中的名称，本项负责让维护者从一条路由找到负责它的代码、数据、测试和说明，并修复复查中发现的契约缺口。

## 维护者应该能找到什么

以“修改数据接入绑定的解析规则”为例，从 Ingest 的 `router/inputs.go` 应能顺着同一业务名找到 HTTP 请求、更新逻辑、绑定版本检查、SQL 和集成测试。修改解析规则定义和创建修订则从 `parsing_rules.go` 进入。两条路径在事务、权限和测试上各有自己的要求。两者都需要分页或审计，并不足以把它们归入同一个“管理”文件。

沿用现有 Go 包和各模块自己的依赖装配。优先在同包内按资源分文件，函数名描述实际行为。只有出现独立职责、真实调用方和清晰的依赖方向才增加包或接口。文件名是否用复数、是否单设 service 文件由项目按实际资源统一。Go 官方支持在同包内分文件，Gin 原生路由组允许把共享中间件挂在相应资源上。[Go 模块组织](https://go.dev/doc/modules/layout) · [Go 包命名](https://go.dev/blog/package-names) · [Gin 路由分组](https://gin-gonic.com/en/docs/examples/grouping-routes/)

## 实施前核实的结构问题

| 范围 | 当前代码与维护影响 | 约定 |
|---|---|---|
| Ingest 管理接口 | `handler/admin.go` 的 `InputStore` 同时声明接入和解析规则操作。`management_lists` 在 handler、model、repository、SQL 四处重复出现，内容横跨两类资源的列表、详情和关联计数。 | 按数据接入、解析规则及其修订归档。接入计数的查询归接入资源，规则列表负责组合展示。只有真实共享的分页逻辑留下共用。 |
| Ingest 事件字段目录 | `registerEventSchema` 在 `router/parsing_rules.go`，已有独立处理器，注册却嵌套在 `deps.Admin != nil` 下。单独装配目录和 IAM 时，目录路由会消失。 | 由事件字段目录自己的路由文件负责注册，显式声明当前读取权限。分别测独立装配和整模块装配。 |
| Ingest 规则定义与写入 | `service/input.go` 放的是 `SaveParsingRuleInput`；repository 的 `ParsingRule.Spec` 到 HTTP 层变成 `Definition`；更新沿用含预期版本的 `CreateParsingRuleParams`。 | 统一使用规则定义 `Definition`。文件名区分数据接入和用例入参。写入参数体现创建、更新的真实区别，预期版本属于需要并发保护的操作。 |
| Ingest 运行时 | `bootstrap/sources.go`、`sourceRefresher`、`repository.LoadInputs`、SQL `LoadSources` 指向同一接入快照；`SourceVersion`、`SourceActivation` 也进入 Redis 观测逻辑。 | 对接入版本、配置刷新、激活确认统一采用 input 术语。保留“源字段”、事件来源和协议生产者的独立含义。核对 Redis 编码字段及实际读写双方。 |
| Ingest 数据流 | `pipeline/pipeline.go` 包含接收、解析、事件构造、分区、队列排空与指标；`consumer.Worker` 实际由 `bootstrap/store_events.go` 装配，负责 Kafka 到 ClickHouse 的事件写入。 | 先在原包内按处理阶段分文件，让事件写入职责从装配和类型名可见。保留有明确职责的 parser、normalizer、channel 及事件存储。 |
| IAM 接口 | 已有 `router/users.go`、`roles.go` 可作样板。`router/account.go` 同时登记认证和个人资料；`handler/server.go` 包含登录、健康检查、服务鉴权、审计和目录；`handler/management/management.go` 实际只处理权限。 | 对齐认证、当前用户、用户管理、角色、权限、服务鉴权与审计。用户可委派权限列表与服务凭据读取的目录分别保留认证边界。 |
| IAM 数据与用例 | `repository/lists.go` 和 `queries/lists.sql` 混合用户、角色、审计游标；`service/lists.go` 与 `role_queries.go` 分散同类行为；`model/http.go` 汇集多类 DTO。角色查询跨层出现 `GetRole/Role/RoleByID`，全量替换用户角色又有 `SetUserRoles/ReplaceUserRoles`。 | 查询按资源归属，审计保留游标分页；角色替换明确表达整组替换。测试随资源归档，公共集成装配可复用。仅检查保留用户名的 `ValidateUsernameAvailable` 应按实际检查命名；并发重名仍由数据库唯一性保证。 |
| Console | `handler/server.go` 同时暴露探针与授权上下文。启动装配及路由保护都使用 IAM 客户端，只有上下文是 Console 的业务接口。 | 区分健康探测、上下文处理与路由鉴权，保持一个已装配的 IAM 客户端。当前职责无需增设数据库、仓储或转发型服务。 |
| 共享代码、SQL 和文档 | 共享 `httpx/middleware.Session` 自称只验证会话，实际检查读取用户权限，三个服务未调用它。Ingest 两类删除、IAM 权限及角色基线写入仍有静态业务 SQL 散落在 Go。结构指南还引用 `mappings.go`，各指南对事务和 Store 的规定也有出入。 | 移除该未用共享入口，保留 IAM 实际使用的会话中间件。命名 SQL 放到所属 queries。区分用例编排事务与同库业务变更加审计的原子写入，写清接口的实际消费方。 |

## 复查确认的行为问题

以下为按当前工作树追踪调用与 SQL 得出的结论。运行时复现及修复验证列入[实施计划](plan.md)。

| 优先级 | 触发条件与影响 | 修复后的行为 |
|---|---|---|
| 高 | 事件回查使用 `:event_id`，共享 Guard 三处读取 `Param("id")`。IAM 的审计目标约束同时缺少 `event`。当事件读取被 IAM 拒绝，或合法用户查不到事件时，审计写入可能失败，调用方仍收到原业务响应。 | 为每个资源声明目标类别和 ID 参数；IAM 接受事件类型。持有合法 UUID 的失败与拒绝可按事件定位；无合法 ID 的拒绝仍可按请求号定位。 |
| 高 | IAM 的 `RecordServiceAudit` 拒绝非法 `event_id`，却会静默丢弃解析失败的 `target_id` 和 `decision_id`，仍写入审计。同一条服务上报可能成功却丢失关联。 | 入站明确区分缺省、合法和非空非法 ID。后者返回请求错误，不能以丢字段降级成成功。共享 Guard 对外部不合法 URL 参数在构造事实时省略 ID，保持拒绝事实可记录。 |
| 中 | Ingest 的更新 DTO 和 Web schema 都放行空 PATCH。对存在的接入提交 `{}` 或仅 `rotate_token:false`，SQL 仍增加 revision、更新时间，并走成功审计事务。Web 也允许发送格式错误的规则 UUID，或绑定规则却缺少预期版本，后端会拒绝。 | 拒绝没有变更意图的请求。显式 `enabled:false` 可以停用。前后端对绑定、解绑、预期版本和令牌轮换使用同一组用例，保留事务中的并发版本复核。 |
| 中 | 对存在的 Syslog 或 Kafka 接入调用 PATCH 并传 `rotate_token:true`，SQL 的 HTTP 协议条件筛掉该行；`classify` 把无返回行统一转为“未找到”。调用方会误判资源已删除。 | 仅 HTTP 接入能够轮换推送令牌。向已有的其他协议接入轮换应返回操作不适用，真正不存在的 ID 才返回 404。 |
| 中 | IAM 的服务权限目录先校验读目录权限，再返回全局所有键。`iamclient.ValidateActions` 只检查键存在。若令牌能读目录却缺业务动作，Console 启动和就绪可通过，访问上下文时才失败。Ingest 启动也使用同一检查。 | 让启动校验能识别凭据实际允许的动作。区分服务凭据缺权、用户缺权、IAM 不可用。保持用户权限管理接口的含义。 |
| 中 | Ingest 每秒尝试投递审计，持续的数据库错误或有待投递事件时持续的 IAM 错误会随失败轮次重复打印同类 Error，恢复没有对应的投递状态记录。 | 记录首次故障、原因变化和恢复。保留逐条永久拒绝的可定位记录、待投递指标和原有重试及幂等策略。 |

证据入口：[Ingest 路由](../../../src/apps/ingest/internal/router/routes.go) · [共享 Guard](../../../src/packages/go/httpx/middleware/authz.go) · [IAM 审计约束](../../../src/apps/iam/migrations/00003_parsing_rule_target.sql) · [服务审计写入](../../../src/apps/iam/internal/service/audit.go) · [接入更新 SQL](../../../src/apps/ingest/internal/repository/queries/inputs.sql) · [Web 请求契约](../../../src/apps/web/src/spx/api/ingest/schemas.ts) · [IAM 服务目录](../../../src/apps/iam/internal/handler/permissions.go) · [Console 就绪检查](../../../src/apps/console/internal/handler/health.go) · [Ingest 启动及投递](../../../src/apps/ingest/internal/bootstrap/serve.go)。

## 验收范围

结构调整须能沿资源追到 router、handler、实际用例、repository、命名 SQL、测试及模块 README。公开路由、权限键、SQL 结果形状、排序和分页、令牌一次性返回、事务及事件交付语义均纳入回归。本轮列出的 HTTP 校验和服务权限契约变动须逐项验证调用方。运行中持续增长的审计与事件数据分别沿用现有 PostgreSQL 与 ClickHouse 访问路径。

以 [AGENTS.md](../../../AGENTS.md)、[后端结构](../../development/backend-structure.md)、[数据访问](../../development/data-access.md)、[数据库设计](../../development/database-design.md)和[测试分层](../../development/testing.md)为项目依据。生成物通过生成器更新。维护中的文档、脚本和代码示例随归属同步；历史需求计划保留当时语境。
