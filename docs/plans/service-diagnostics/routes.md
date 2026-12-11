# IAM、Console、Ingest 接口日志审查

本文中的提交链接指向当时审查的实现。当前 Ingest 的可执行入口及数据契约见[模块说明](../../../src/apps/ingest/README.md)。

范围为三个 Go 服务完整装配时注册的 52 个 HTTP 方法与路径。按 26 个 IAM、3 个 Console 和 23 个 Ingest 接口逐项核对。表中以模块前缀为基准，探针与指标使用根路径。已沿路由、守卫、处理函数、实际用例及查询检查源码。接口表保留实施前审查与建议；实测场景和覆盖边界见[实施验收记录](plan.md#验证结果)。

## 实施前发现的诊断缺口

| 优先级 | 已确认的路径 | 影响和处理 |
|---|---|---|
| 高 | IAM 的 `repository.Open` 设置连接上限后直接建池。现有 `QueryTracer` 仅被单测直接调用 | 运行连接池没有接入这组查询日志，已在排障指南标注现状。先在运行池接通，走正常启动路径测试；在 Ingest 的 pgx 池复用时保持同一脱敏边界。[连接池](../../../src/apps/iam/internal/repository/database.go) · [日志器](../../../src/packages/go/postgresql/logging.go) |
| 高 | Ingest 的 `ListInputPage` 等查询直接向上返回 PG 错误，`writeRepositoryError` 的兜底一律返回 400 | 数据库断连会被呈现为请求错误。先给绑定、编译和校验失败明确归类，再对依赖不可用和未知内部错误分别处理；不能只把兜底从 400 改成 500。查询边界记录操作、耗时和受控错误。[列表查询](https://github.com/EayonLee/SecPlexus/blob/aea08f1a33a47feba39b9cc22656f50088988242/src/apps/ingest/internal/repository/management_lists.go) · [错误映射](https://github.com/EayonLee/SecPlexus/blob/aea08f1a33a47feba39b9cc22656f50088988242/src/apps/ingest/internal/handler/admin.go) |
| 高 | IAM 登录及二次认证的 IP 守卫收到任意 `CheckIP` 错误，都写 Warn 和 `ip_rate_limited`；限流器能返回 Redis 不可用 | 429 和依赖故障需要不同处置。真实超额用 Warn；依赖出错用 Error，并用请求号关联相应响应。[路由守卫](../../../src/apps/iam/internal/router/routes.go) · [限流器](../../../src/apps/iam/internal/authentication/ratelimit.go) |
| 高 | Ingest 刷新器把 `err.Error()` 存为 degraded；就绪检查把这段文本原样记作 reason | 依赖错误细节可能进入日志，探针还会重复放大。保留稳定失败阶段，在首次故障处用受控错误输出；探针复用状态。没有据此认定已泄露凭据。[刷新](https://github.com/EayonLee/SecPlexus/blob/aea08f1a33a47feba39b9cc22656f50088988242/src/apps/ingest/internal/bootstrap/sources.go) · [就绪检查](../../../src/apps/ingest/internal/bootstrap/serve.go) |
| 中 | IAM `Authorize` 的事务出错和策略拒绝共用 `iam.authorization_rejected` 的 Warn 分支 | 将查权限失败与确有证据的拒绝区分。值班人员才能判断应该查 PG 还是查用户角色。[授权用例](../../../src/apps/iam/internal/service/service.go) |
| 中 | Console `Ready` 丢弃 `ValidateActions` 的错误并返回 503；普通鉴权的 RPC 日志不覆盖目录调用 | 首次不可用、原因变化和恢复留痕，区分连接、凭据、解码和目录缺项。恢复时 Info。[处理函数](../../../src/apps/console/internal/handler/server.go) · [目录调用](../../../src/packages/go/iamclient/audit.go) |

## 怎么读接口表

每行的中列是现有调用链及已知信号，末列是保留或补充的记录位置与字段。共有边界只实施一次：

- IAM 用户路由共同经过会话、来源保护与错误处理。会话装载、提交和补偿已有独立事件。管理写入共用 `Manage`：锁、身份复核、权限、变更、审计和提交有 phase，提交完成才记 Info。数据库记录补到连接池后，通过同一请求号关联；普通查询成功不另加一条 Info。
- Console 和 Ingest 的用户守卫复用 IAM 客户端。正常授权有 Debug，带耗时及上游请求号；失败时用 `rpc.failed` 查原因。请求尚未到达上游时没有上游请求号。业务表只列守卫之后的路径。
- Ingest 管理写入复用 `AdminStore.write`。建议在一次事务结果中区分 begin、业务变更、审计出箱和 commit。Info 记录已提交的动作和资源；预期版本冲突用 Debug 或按需汇总，真实权限拒绝用 Warn；依赖、存储或不变量失败用 Error。提交结果不确定时只报告“未获确认”，禁止断言“已回滚”。
- 运行日志以排障为目的。关联字段取服务端生成或校验过的 ID。禁止记录搜索词、游标原文、设备报文、样本、规则正文、凭据、SQL 参数及上游响应体。列表规模和耗时可以记录；空列表本身无需告警。

## IAM · 26 个接口

前缀 `/api/v1/iam`。查询指 PostgreSQL，登录限流另走 Redis。[路由](../../../src/apps/iam/internal/router) · [处理函数](../../../src/apps/iam/internal/handler) · [认证](../../../src/apps/iam/internal/authentication) · [业务用例](../../../src/apps/iam/internal/service) · [SQL](../../../src/apps/iam/internal/repository/queries)

| 方法及路径 | 主要处理与已有诊断 | 日志决策及排查用途 |
|---|---|---|
| `GET /health/ready` | ReadyCheck 先 Ping PG 再 Ping Redis，失败已有 dependency.unready；用户路由前置会话也可能先失败 | 保留 Error 的 dependency，结合 session.load_failed 判断是否进到探针。稳定成功 Debug，依赖恢复 Info，持续失败控制重复量。 |
| `GET /auth/context` | AuthContext 从 CSRF 上下文取得令牌；业务函数无查询 | 保留请求完成与共有会话错误即可；诊断来源拒绝看中间件，禁止输出令牌。 |
| `POST /auth/login` | CheckIP → Authenticator.Login → 账号限流、密码校验、PG 会话与审计 → SCS 提交。已有认证失败和提交成功事件 | 修正 IP 守卫误报；Warn 区分拒绝/容量，Error 区分依赖/提交，成功 Info 留在提交后。按 request_id 查，禁止用户名和密码原文。 |
| `POST /auth/reauthenticate` | CheckIP → Resolve → Reauthenticate → 刷新认证并提交；已有 auth.reauthenticated 和密码不符事件 | 同一 IP 故障修复覆盖此接口。Warn 区分凭据拒绝、会话过期；Debug 可指出复核阶段，Error 定位持久化失败。 |
| `POST /auth/logout` | Resolve → PG Revoke 与审计 → Manager.Destroy → 清 Cookie。已有 session.revoked | 区分逻辑会话已撤销与后续存储会话清理失败；后者 Error 带阶段，只记录逻辑 ID。 |
| `GET /me` | Me → Resolve、UserRoles、有效/基线权限、ReadUserProfile | 成功只保留访问日志。查询异常/慢时从查询边界看角色、权限或资料读取；客户端取消 Debug。 |
| `PATCH /me` | 有时区变更走 UpdateTimeZone 和同事务审计，有效提交已有 iam.timezone_updated；未传时区走 Me | Info 只用于已提交变更；区分校验失败、更新和审计失败。普通资料回读不另记“更新成功”。 |
| `POST /me/password` | Check → ChangePassword → 锁、核验旧密码、更新凭据版本、撤销会话、审计；已有成功日志 | 保留成功 Info；拒绝用安全原因，依赖/事务错误带阶段。旧密错误与 Redis 不可用必须能区分。 |
| `GET /users` | ListUsers → 授权、ListUsers 与 UserRolesByUserIDs 批量补齐 | 查询边界记录慢/失败及操作名，区分主查询与角色补齐；需要时 Debug 给页大小和返回数。 |
| `GET /users/:id` | User → 授权、GetUserSummary、角色读取 | 合法 ID 查无记录可按请求号看 404；PG 错误 Error，慢查询 Warn，不输出用户资料。 |
| `POST /users` | CreateUser → 校验与密码散列 → Manage、InsertUser、InsertPassword 和分配角色 | 保留管理提交 Info；同名等已知冲突与凭据表插入失败分开，事务前的失败不能冒充事务回滚。 |
| `PATCH /users/:id` | UpdateUser → Manage、LockedAccount、资料/状态修改，状态变化可能撤销会话 | 托管账号和自身操作保护看拒绝原因；提交 Info 标明目标，区分变更失败与会话撤销失败。 |
| `DELETE /users/:id` | DeleteUser → 锁定账号、保护检查 → DeleteUser、审计 | 判断保护拒绝、目标不存在还是数据库删除失败。安全拒绝 Warn，提交 Info；不复制被删用户信息。 |
| `PUT /users/:id/roles` | ReplaceUserRoles → 锁、现有角色、委派及管理员保护 → 替换角色关系 | 区分授权拒绝与关系写入失败。Info 记录动作和目标，授权差异回查事务审计，避免重复输出整套权限。 |
| `POST /users/:id/reset-password` | ResetPassword → Manage、锁、凭据版本递增、写密码与撤销会话 | 已提交 Info；发生依赖失败时区分版本、凭据、撤销或审计步骤。绝不打印任何密码或散列值。 |
| `GET /roles` | Roles → ListRoles、RolePermissionsByRoleIDs 批量加载权限 | 查询慢时区分角色分页/权限补齐，用返回数帮助定位放大。正常快速请求无额外 Info。 |
| `GET /roles/:id` | Role → RoleByID、GetRoleSummary 及权限读取 | 保留 404；查询 Error 和慢查询 Warn 带操作，详情权限集合不打印。 |
| `POST /roles` | CreateRole → Manage、委派校验、CreateRole、GrantRolePermissions | 区分角色名冲突、不可委派、写权限失败；创建后的 Info 与持久化审计相互关联。 |
| `PATCH /roles/:id` | UpdateRole → Manage、RoleGrants、内置保护、UpdateRole | Warn 记录受保护操作；已知重名冲突无需基础设施告警。用目标 ID 和阶段查更新结果。 |
| `DELETE /roles/:id` | DeleteRole → RoleGrants、内置及引用保护、删除与审计 | 区分仍被使用、内置保护和 PG 失败；只在提交后记删除 Info。 |
| `PUT /roles/:id/permissions` | ReplaceGrants → Manage、当前授权、委派检查、ReplaceGrants | 调查“改了没生效”时先看提交与授权决定，再查审计差异。写授权失败 Error，禁止每个权限键打一条。 |
| `GET /permissions` | PermissionCatalog → Authorize、Resolve、EffectivePermissions、Permissions，计算可委派性 | 查询异常记录操作；“看得到但不能分配”按角色与委派规则检验，不能将正常筛选记为权限故障。 |
| `GET /audit-events` | ListAuditEvents → 授权、解析游标 → PG 时间和 ID 游标分页 | 游标非法是输入问题；慢翻页记录耗时、页大小和是否有游标，原文和审计明细不写日志。 |
| `POST /authorize` | 服务凭据 → 来源/CSRF → 装载原用户会话 → Authorize 事务；已有允许/拒绝记录 | 修正依赖失败被记为拒绝。允许 Debug 带 decision_id；无权限 Warn 带 action；会话/数据库不可用 Error 带阶段。 |
| `POST /audit-events` | 服务凭据 → RecordServiceAudit → AppendAudit / InsertAuditEvent，按事件 ID 幂等 | 入参非法与 PG 写失败分开；关联已验证 audit event ID 和原请求号。成功重投不重复记为一次新管理操作。 |
| `GET /permission-catalog` | 服务凭据与动作白名单 → 读取内置授权目录、排序返回；无需查询 PG 业务表 | 失败看服务凭据拒绝，正常探测无额外 Info。调用方发现缺少某权限时，在调用方记录目录校验失败。 |

## Console · 3 个接口

前缀 `/api/v1/console`。当前业务处理函数没有自己的数据库查询。[路由](../../../src/apps/console/internal/router/routes.go) · [处理函数](../../../src/apps/console/internal/handler/server.go) · [IAM 客户端](../../../src/packages/go/iamclient)

| 方法及路径 | 主要处理与已有诊断 | 日志决策及排查用途 |
|---|---|---|
| `GET /health/live` | Live 直接报告进程能响应，共有中间件目前只把成功的 ready 降为 Debug | 健康轮询成功可同样降为 Debug；不引入 IAM 或数据库探测。 |
| `GET /health/ready` | Ready → ValidateActions 调 IAM 权限目录；四类故障均对用户返回 503 | 依赖首次失败 Error，记录阶段/耗时及可用的上游号；恢复 Info。同一原因不按探针频率刷屏。 |
| `GET /context` | Guard.Authorize → IAM RPC；Context 使用守卫提供的 principal 和 decision_id | 保留已有 RPC 失败和允许 Debug。若守卫已成功却取不到 principal，属于内部契约异常，应与正常无会话区分；成功不再打印身份资料。 |

## Ingest · 23 个接口

前缀 `/api/v1/ingest`。PG 存规则、接入和审计出箱，Redis 提供接入观测及限流，ClickHouse 保存标准事件；字段目录来自内嵌契约。[路由](../../../src/apps/ingest/internal/router) · [处理函数](../../../src/apps/ingest/internal/handler) · [规则用例](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/service/parsing_rule.go) · [管理仓储及 SQL](../../../src/apps/ingest/internal/repository)

| 方法及路径 | 主要处理与已有诊断 | 日志决策及排查用途 |
|---|---|---|
| `GET /health/ready` | ReadyHandler → Redis Ping、进程内快照租期；可服务但刷新降级时有 input.degraded | Error 区分 Redis 不通和租期已失效；仍可受理的降级用 Warn，恢复 Info。停止逐探针重复输出原始错误。 |
| `GET /metrics` | 内存管道计数 + PG AuditOutboxHealth 有界查询，读取出箱失败时 available=0 | 正常抓取 Debug 足够。只在出箱指标持续不可读或状态变化时告知运维；不要把缺测看作积压为零。 |
| `POST /events/:input_id` | DevicePush → 快照/令牌 → Redis 限流 → 并发额度 → 拆报文、SubmitTracked → 等 Kafka 确认；已有 submit_aborted | 一次异常结果给出已校验的 input_id、失败阶段、消息总数、入队数、已确认数。部分确认也是 202，按 Warn 汇总；Redis 故障 Error，正常投递看指标。单次请求内未确认的事件仍可能稍后发布。 |
| `GET /events/:event_id` | 授权 → ID 与最长 31 天时间窗 → ClickHouse ReadEvent，半开区间 + FINAL；已有 ingest.event.read_failed | 有效范围未命中是 404；依赖错误与响应不是合法事件 JSON 要可区分，日志记录阶段、耗时、窗口长度。禁止输出 SQL、事件正文或含查询参数的 URL。 |
| `GET /inputs` | ListInputs → ListInputPage，越页可能回读首页 → inputModels 批量读 Redis 流量与生效状态 | PG 失败用 Error；PG 成功而观测不可用时仍可返回 200，记录观测依赖降级/恢复，区分“没有流量”和“统计未知”。 |
| `GET /inputs/counts-by-rule` | MappingInputCounts 校验规则 ID 列表 → PG 批量计数 | 数量为零正常；慢查询记录 ID 数量和耗时，查询失败 Error。无需输出整个 ID 列表。 |
| `GET /inputs/:id` | ReadInput → PG 配置 → inputModels 读 Redis 并比较期望修订、凭据代次和解析规则版本 | 正常详情无额外 Info；疑似未生效时按 input_id 查加载/确认日志及版本差异，区分观测缺失、快照过期和配置异常。 |
| `POST /inputs` | CreateInput → 校验 Kafka 凭据配置与 broker 范围、规则版本 → PG CreateInput 与出箱 | 提交 Info 带接入 ID、协议和已验证规则版本。不能把“配置已保存”记作“已开始接收”。冲突与依赖失败分开，禁止令牌、摘要和 broker 连接细节。 |
| `PATCH /inputs/:id` | UpdateInput → 绑定/解绑规则、开关或轮换令牌 → PG 更新及出箱 | 提交 Info 标明变更种类和新修订；据此追刷新器对该修订的确认。令牌轮换只记发生事实。 |
| `DELETE /inputs/:id` | DeleteInput → PG 删除及出箱，运行实例随后刷新 | Info 记录已提交删除，运行通道停止看独立事件。查无目标走 404；数据库或出箱失败 Error。 |
| `GET /parsing-rules` | ListMappings → ListMappingPage，摘要及总数，越页回读 | 失败记录查询操作；慢查询 Warn，Debug 可看页大小、是否回首页。无匹配结果无需告警。 |
| `GET /parsing-rules/:id` | ReadMapping → PG ReadMapping → mappingFromRow 投影定义和验证摘要 | 现有投影忽略部分 JSON 解码错误。如存在不符合目标类型的存储内容，应标明是存量数据解码失败，避免表现为一个无字段的正常规则；带规则 ID 和版本，不输出定义。 |
| `POST /parsing-rules/extract` | ExtractMapping → CompileExtraction → 按样本提取、脱敏和类型预览；无规则表写入 | 正常试错可用 Debug 汇总编译结果、样本数及受控原因。某个样本不匹配不升为 Error，输入输出样本均不进日志。 |
| `POST /parsing-rules/validate` | ValidateMapping → CompileDraft；编辑态可查当前版本 → 校验分支和样本预览，编译不通过也可能返回 200 | Debug 区分编译失败、验证不足和未命中；仅带计数、受控原因和已知版本。版本冲突回到修订；读取 PG 失败单独 Error。 |
| `POST /parsing-rules` | CreateMapping → saveRule → SaveRule 准备与验证 → PG 规则、首个修订及出箱 | 验证未通过可 Debug 摘要；Info 在事务提交后给出规则 ID、版本。SQL/出箱失败 Error，不能把样本校验失败算系统故障。 |
| `PATCH /parsing-rules/:id` | UpdateMapping → SaveRule → 核对当前规则和验证 → 按预期版本更新及保存修订 | 版本冲突带 expected_version，当前版本仅在已经取得时记录；提交 Info 带新版本。无须为写日志再查一次库。 |
| `DELETE /parsing-rules/:id` | DeleteMapping → 限制内置规则删除、处理引用约束 → 删除与出箱 | 仍被接入引用是可解释的冲突，删除成功 Info；真正数据库错误 Error。记录规则 ID，避免为日志枚举全部引用。 |
| `GET /parsing-rules/:id/revisions` | 校验 before_version → PG ListMappingRevisions 取一页加一行 → 解码验证摘要 | 非法请求与存储摘要解码异常分开。后者 Error 带规则/版本，分页耗时仅在慢或 Debug 时输出。 |
| `GET /parsing-rules/:id/revisions/:version` | readRevision → PG ReadMappingRevision → 解码定义对应的验证摘要 | 缺失修订是 404；数据库或摘要解码异常不能折叠为 400。日志仅记录经校验的 ID、版本和阶段。 |
| `POST /parsing-rules/:id/revisions/:version/restore` | 读历史修订 → 核对执行摘要及验证记录 → PrepareRuleWrite → 按期望版本写出新修订 | 区分历史修订未通过验证、当前版本冲突及事务失败；成功 Info 带来源版本、生成版本。恢复成功后旧修订仍可查询。 |
| `GET /event-schema` | EventSchema.List → 当前或指定版本内嵌目录 → 事件类摘要；无业务 DB | 正常用访问日志即可。查不到请求的契约版本与进程启动加载契约失败应分别定位。 |
| `GET /event-schema/classes/:class_uid` | GetClass → 校验 UID → 查目录版本和具体类 | 非法数值、未知版本和类不存在是不同用户问题；需要诊断时 Debug 给受控原因和合法 UID，无需每个 404 打 Warn。 |
| `GET /event-schema/fields` | Fields → 当前或指定内嵌目录 → 去重字段定义 | 正常请求不输出整个目录或字段名；调查响应慢时用访问耗时、字节数和契约版本。 |

## 值班排查步骤

| 现场问题 | 从哪里查起 | 怎么判断下一步 |
|---|---|---|
| 用户改角色时报错 | 取响应的 X-Request-ID，在 IAM 查 iam.management.completed 的 action、phase、outcome | authorize 阶段拒绝查角色与二次认证；apply_change 看目标保护和结果码；append_audit/commit 查数据库。若没有管理事件，向前查绑定、限流和会话。执行查询失败时可按同一请求号关联 postgresql.failed；取连接失败时查看业务结果。 |
| Console 返回 503 | 先确认是 /context 还是 /health/ready | 前者在 Console 查 rpc.failed，拿到 upstream_request_id 再到 IAM 查；连接未建立先查连接或超时。后者在 Console 查 dependency.unready，按 transport、upstream_rejected、upstream_unavailable、decode_result、catalog_drift 定位；恢复查 dependency.recovered。 |
| 数据接入显示已保存，却收不到 | 从配置审计取 input_id、修订和操作时间；核对实例加载、生效确认与观察值 | Syslog 查监听是否成功绑定；Kafka 接入查消费者启动、分区暂停和位移保留边界；HTTP 查令牌和限流。确认观测可用之后再解释计数为零。 |
| 设备返回 202，但事件没查到 | 看响应里的 accepted/rejected，再查该接入的统计、解析状态和 publish.retry | 未确认部分不能当成已入库。已确认只说明发布成功。到 store-events 查投影隔离、写入、位移提交；查询端再核对事件 ID 与时间窗。从 HTTP 切到消费进程使用批次的实际 Kafka 分区/位移，现状没有证明一条 request_id 可贯穿 Kafka。 |
| 管理操作成功，审计页面迟迟没有记录 | 先确认管理事务已提交，再看审计出箱可用性、深度和最老等待时间 | 无法读取指标与深度为零含义不同。查 audit.delivery_failed / audit.delivery_rejected；暂时不通与永久拒绝分别处置。重投用原审计 ID 核对，不能重复执行业务变更。 |

后台衔接以[接入刷新](https://github.com/EayonLee/SecPlexus/blob/aea08f1a33a47feba39b9cc22656f50088988242/src/apps/ingest/internal/bootstrap/sources.go)、[Kafka 接入](https://github.com/EayonLee/SecPlexus/blob/837fefdfab8a436508b88b4b9e5098bed6266efe/src/apps/ingest/internal/channel/kafkachannel/consumer.go)、[发布确认](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/pipeline/delivery.go)、[存储批处理](https://github.com/EayonLee/SecPlexus/blob/aea08f1a33a47feba39b9cc22656f50088988242/src/apps/ingest/internal/consumer/worker.go)和[审计出箱](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/repository/admin_store.go)为准。建议后台正常批次只记 Debug；分区暂停、首次重试或持续异常摘要用 Warn；不可继续的依赖失败用 Error；首次生效、恢复和停止用 Info。多分区批次的位移必须按实际分区关联，不能把日志中的一段连续区间当成每个事件的交付证明。

方法参考 Google SRE 的症状与原因分离、OWASP 对主体/动作/结果/敏感值的要求，以及 Prometheus 对队列和离线流水线的监控做法。已存在的请求量、延迟和积压信息优先通过指标和访问日志查看。法规合规、生产容量和故障复现不属于本次静态审查结论。[Google SRE](https://sre.google/sre-book/monitoring-distributed-systems/) · [OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html#event-attributes) · [Prometheus instrumentation](https://prometheus.io/docs/practices/instrumentation/)
