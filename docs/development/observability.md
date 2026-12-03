# 运行日志与错误定位

Go 服务通过 `src/packages/go/logging` 和 `log/slog` 输出 JSON。Rust 服务通过 `spx-logging` 和 tracing 输出 JSON。两者由模块 YAML 配置级别、stdout、文件和轮转，遵守同一套事件、关联标识和脱敏约定。本地默认文件包括 `logs/iam.log`、`logs/ingest.log`、`logs/ingest.store.log` 和 `logs/console.log`。容器由运行平台收集 stdout。Rust Ingest 由 Tower 传递请求标识，接入和管理接口按需要在日志事件中写入 `request_id`。

## 开发与评审

为新接口、任务或依赖写日志前，先写出值班人员要区分的两种结果。例如“登录被限流”和“Redis 故障导致无法检查额度”都可能阻止登录，处置办法却完全不同。沿真实调用链找到能区分它们的位置；已有事件能给出答案时可直接复用。

| 记录位置 | 写什么 | 级别怎么选 |
|---|---|---|
| HTTP 中间件、服务客户端 | 请求号、路由或上游操作、耗时、状态；收到上游响应后才有关联号 | 普通请求沿用访问日志，正常高频内部调用用 Debug。异常按实际原因区分拒绝与依赖失败 |
| 业务用例和事务 | 稳定动作、已校验的目标、阶段与结果 | 提交后记 Info；安全拒绝、真实超额用 Warn；内部失败用 Error。提交响应丢失时只能记录未确认 |
| 存储与外部依赖 | 受控错误类别、可用的协议码或 SQLSTATE、耗时 | 慢调用 Warn，依赖故障 Error；正常取消和临时排查细节用 Debug |
| 消费者、刷新器和探针 | 首次失败、原因变化、恢复，以及批次或分区的实际进度 | 恢复 Info，可重试异常 Warn，无法继续处理 Error。用指标表达持续吞吐和积压 |

**例：角色权限修改失败。** HTTP 中间件回答“哪个请求失败”；IAM 的 `iam.management.completed` 回答“改哪个目标、停在哪个阶段”。若 `phase=append_audit`，先查审计写入；若 `phase=authorize`，先查授权决定。通过同一个 `request_id` 关联。输出字段用稳定的英文键，消息用简短英文；需要定位资源时使用可信 ID。受控错误用 `logging.Error(err)` 提取，禁止直接把错误全文放进 `reason`。

**验收。** 从真实路由、建池入口或 worker 触发目标场景，核对级别、事件名、阶段、关联字段和最终结果；再用带测试标记的敏感输入确认日志未包含它。涉及高频重试时，连续触发相同故障并恢复，检查重复输出量和恢复记录。模块 README 说明具体排查入口。项目通用规则见 [AGENTS.md](../../AGENTS.md#logging)。结构化字段和敏感信息边界参考 [Kubernetes 系统日志](https://kubernetes.io/docs/concepts/cluster-administration/system-logs/#structured-logging)和 [OWASP 日志指南](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html#data-to-exclude)。

## 从一条失败请求定位

1. 从 API Result 的 request_id 或 X-Request-ID 找到 Go 的 `http.completed` 或 Ingest 的 `ingest.http.completed`。看 route、method、status 和 duration_ms，route 是注册模板，不含查询值。探针故障按组件提供的就绪状态定位。Ingest HTTP 访问日志省略固定的就绪探针。
2. IAM 管理操作看 `iam.management.completed` 的 operation、actor_id、target_id、phase 和 outcome。phase 区分锁、身份复核、授权、修改、审计和提交；只有数据库提交成功才记录 committed。事务审计仍是数据库中的事实来源，运行日志不替代审计。
3. IAM 的运行连接池都装配了 [pgx QueryTracer](../../src/packages/go/postgresql/logging.go)。用同一请求号查 `postgresql.failed` 的 SQLSTATE、约束或表名。一秒及以上的成功查询产生 `postgresql.slow`。连接池取连接失败可能发生在执行查询之前，此时从业务事件和就绪检查定位。
4. Console 内部调用看 `rpc.failed` 的 reason、code、status、upstream_request_id。transport 区分连接/TLS/超时，decode_result 等表示协议异常，authorization_rejected 是上游拒绝；用 upstream_request_id 到 IAM 查对应请求。上游标识仅作关联，不当身份凭据。
5. Web 服务端的 `web.request_failed` 包含框架 route/route_type、error_kind 与 digest；digest 可关联 Next 服务端错误记录。这个入口不记录请求对象或原始错误文本。Web 代理的 web.proxy_forwarded 表示已收到上游首部并转交响应流，不冒充流已发送完成；upstream_request_id 可关联 Go 请求。代理连接失败返回同一标识的 503 Result 和响应头。浏览器 APIError 保留 requestID；协议或网络故障输出受控阶段，非 JSON 401/503 仍正确失效身份或标记不可用。

## 核心覆盖点

| 入口 | 关键事件 | 诊断信息 |
|---|---|---|
| IAM / Console HTTP | http.completed、http.panic | 请求关联、匹配路由、状态/字节/耗时；panic 类型和代码栈位置 |
| IAM 请求来源与 CSRF | security.csrf_rejected、security.origin_rejected | 来源或 CSRF 拒绝。普通绑定失败查看 HTTP 结果及处理函数，不假设有独立的校验日志 |
| 登录及二次认证 | auth.login_failed、auth.login_rejected、auth.reauthenticate_failed、auth.login_succeeded、auth.reauthenticated | 失败类别；成功仅在 SCS 持久化之后记录用户和逻辑会话 ID |
| 会话加载/提交/补偿/撤销 | session.load_failed、session.commit_failed、session.compensation_failed、session.revoked | 失败阶段、数据库诊断、已验证资源标识；不记录 Cookie/token |
| 能力鉴权 | iam.authorization_allowed、iam.authorization_rejected、iam.authorization_failed | action、决定标识、耗时；正常高频鉴权只在 Debug |
| 管理写操作 | iam.management.completed、ingest.management.completed | IAM 记录管理阶段与结果。Ingest 接入和规则在提交后记录动作、操作、目标和请求 ID。 |
| 改密 | iam.password_changed | 更新凭据和撤销旧会话的事务已提交；不记录新旧密码 |
| PostgreSQL / Redis | dependency.failed、dependency.unready、dependency.recovered | 区分建连与就绪故障，看 dependency 和可用的受控错误类别 |
| 内部 IAM 调用 | rpc.completed、rpc.failed | 请求和上游请求关联、action、受控失败阶段、TLS/网络错误类别 |
| Rust Ingest HTTP | ingest.http.completed、ingest.authorization.denied、ingest.authorization.unavailable | 完成记录包含请求 UUID、方法、路由模式、状态与耗时。用拒绝或授权依赖失败区分权限与故障。 |
| Ingest 详情回查 | ingest.storage.read_failed、ingest.observation.read_failed、audit.write_failed | 区分 ClickHouse 读取失败、Redis 诊断不可用及 IAM 审计写入失败。只有独立授权与审计均完成后，才返回原文。 |
| Ingest 数据接入 | ingest.inputs.refresh_failed、ingest.input.stopped | 查接入刷新与通道启动，按来源 ID 定位。 |
| Ingest 归档与审计 | ingest.events.store_starting、ingest.events.store_stopped、audit.delivery_failed、audit.delivery_recovered、audit.delivery_rejected | 核对 Kafka 位点、ClickHouse 结构及待投递审计。 |
| 启动、关闭与迁移 | service.stopping、service.listener_failed、migration.completed、migration.failed | 生命周期阶段、耗时和安全诊断；初始化/就绪失败仍失败退出或返回 503 |
| Next 服务端与代理 | service.started、web.request_failed、web.proxy_forwarded、web.proxy_failed | 框架路由类型、错误类型/digest、上游请求标识与连接失败类别；不记录 URL 查询 |
| 浏览器 API 边界 | api.failed、api.protocol_failed | 请求标识、HTTP 状态、网络/协议阶段；按统一 code 驱动登录失效和业务提示 |

HTTP 结果、业务结果和依赖诊断各有用途；不要在每一层反复打印相同的完整 error。正常查询、字段值、请求体和心跳不作为默认日志。

## 错误响应与敏感信息

普通 API 继续使用统一 Result。预期拒绝映射为现有 400/401/403/404/409/429；已识别的依赖故障为 503，未预期内部问题为 500。前端按 code/status 处理，message 仅展示。原始 cause 保留在服务端错误链，安全诊断只输出类型、受控原因、SQLSTATE/约束或系统错误码，禁止直接记录 err.Error()、数据库 Detail、SQL/参数、Cookie、Authorization、完整请求/响应、密码、账号输入或 DSN。

普通 JSON 在提交响应前遇到异常可返回统一失败；204 与 SSE 保留协议形式。响应已开始后只记录发送故障并结束，不能再拼一份 JSON。SCS 提交失败不发送成功 Cookie，逻辑登录补偿失败单独记录，需要按 request_id 和 session_id 排查。

日志可能包含稳定资源标识，按运维访问边界和保留策略管理。这里没有新增日志上传服务、追踪平台或前端埋点后端。

正常浏览器导航可能取消尚未完成的请求。确认请求上下文已取消时，IAM 和数据库层记录 Debug 取消事件；不将其归类为内部 500 或数据库故障。其他依赖超时、断连和真实服务错误仍按既定级别诊断。

Go 应用 HTTP 由[共享 Gin 中间件](../../src/packages/go/httpx/middleware/gin.go)使用原生 FullPath/Writer 和受控 CustomRecoveryWithWriter 实现；禁止启用 Gin 默认请求转储输出凭据。IAM 的[错误映射](../../src/apps/iam/internal/handler/errors.go)在 SCS 提交屏障内处理 `c.Error/Abort`。

HTTP 推送按进程和原因记录接收拒绝。并发额度耗尽、限流和限流后端不可用使用不同原因。Syslog 分帧、加压及发布失败用同一窗口汇总，并按接入累计丢弃数。首例记录 `ingest.receive_rejected`，结束的 UTC 分钟用 `ingest.receive_rejection_summary` 给出次数。在线解析阻塞任务发生 panic 时记录 `ingest.engine_panic`，省略 panic 内容。归档任务各自记录 `ingest.archive.failed` 和 `ingest.archive.recovered`，记录归档通道；原文进度查询失败使用 `ingest.archive.progress_failed`。

Rust Ingest 在审计出箱首次投递失败时记录警告，恢复时记录结果。永久拒绝带 `audit_id`，按该标识检查保留的出箱记录。权限内的原文访问审计保留决定、用户、会话和可信资源标识，日志与审计均省略原文字节。 [Ingest 运行入口](../../src/apps/ingest/README.md) · [OWASP 审计记录](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html#which-events-to-log)
