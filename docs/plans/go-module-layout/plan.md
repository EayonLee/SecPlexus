# Go 后端全局结构改造计划

Ingest 的后续目录调整见[内部目录分层](../ingest-internal-layout/spec.md)。下文保留当时的迁移范围。

**交付状态**　规范与代码结构已更新。下表列出迁移范围和验收条件，实测结果见文末。当前基线为 `837fefd`；[需求与上游依据](spec.md)说明结构选择，[长期规范](../../development/backend-structure.md)用于后续评审。

## 一、实施范围和先后顺序

按能独立构建、验证和回退的改动分批。每批同时交付源文件、调用方、同包测试、构建入口和引用此次路径的在用文档。保持同一套监听与部署命令，直接替换模块内部导入路径。以下路径省略各模块的 `internal/` 前缀。

| 顺序 | 交付边界 | 进入下一批的条件 |
|---|---|---|
| 0 | 登记当前包、调用、测试入口与历史已修问题 | 能从一个真实接口和一个后台任务分别走到其权限、数据及测试。记录基线提交和实际执行过的测试。 |
| 1 | Console 文件命名；IAM 的 HTTP 边界与认证装配 | 真实会话可提交、拒绝仍可审计；Console 使用同一 IAM 客户端。 |
| 2 | Ingest 解析规则、模型与纯校验包 | 保存、预览与上线处理采用同一实现；语料及 OCSF 检查有实际输出。 |
| 3 | Ingest 接入快照、协议、统计、流水线与事件写入 | 三协议可接收，位移提交、故障重投与事件回查有实库证据。 |
| 4 | 管理用例、审计任务与全局收口 | 完成以真实配置启动、隔离集成、Web 核心流程和路径审查；各模块 README 与最终目录一致。 |

## 二、基线与可追踪清单

1. 用 `go list -deps -test ./src/apps/...` 检查包与测试可装载；用 `go list -f '{{.ImportPath}} {{join .Imports " "}}' ./src/apps/... ./src/packages/go/...` 保存直接依赖清单到本次验证的临时位置。集成测试另用 `-tags=integration`。从路由注册代码记录方法、路径、权限、请求预算、错误映射、返回码、审计动作及目标参数，覆盖用户会话、服务凭据和设备推送入口。
2. 清点文件时同时检查五类引用：Go import、测试和 testdata 的相对路径、生成器和 embed、脚本或 CI 中的显式包路径、维护中的文档及命令示例。检查根 `sqlc.yaml`、Makefile、package.json、scripts、部署构建上下文、.github/workflows、.golangci.yml 和模块 README。历史计划只作为基线；维护文档仍依赖历史相对路径的，在维护文档处改为当前权威入口。
3. 使用现有隔离端点运行改动相关测试。记录运行的包、用例、测试数据规模和跳过原因。先确认现有问题可在原版本复现，再将其归入本批或单独登记。以前一次成功的结果只作比较依据。

## 三、IAM 与 Console

| 当前入口及发现 | 目标和具体动作 | 重点验收 |
|---|---|---|
| IAM [router/routes.go](../../../src/apps/iam/internal/router/routes.go) 同时装配用户与服务路由，登录限流、原因分级和 HTTP 拒绝处理写在匿名函数中。 | 路由仍由 router 决定哪些接口启用哪种保护。模块专有 middleware 移至 `router/middleware`；把登录请求限流处理按职责命名。更新 bootstrap、handler、router 和测试的导入。先核对中间件对 handler/router 的依赖，防止回环。 | 登录与重新认证受相同预算；可信代理、请求大小、CSRF/来源校验、错误传播与会话提交顺序不变；服务凭据入口保持独立。 |
| [handler/server.go](../../../src/apps/iam/internal/handler/server.go) 嵌入 management.Handler 并创建共享密码计算槽位。management 包注释还列出组织，实际文件处理用户、角色、权限、审计。 | 将处理方法归回同包的资源文件；拆清“用户可见权限”与“服务权限目录”，保留资源名称及认证边界。依赖装配由 bootstrap 负责，一份槽位预算供认证和管理密码操作使用。同步处理器构造及测试装配，校对包注释、方法与接收者名。 | 用户管理和服务读取各测允许与拒绝；复核并发密码计算仍受同一上限。单行路由可保留在 routes.go，不为单行注册再加转发。 |
| IAM authentication 负责凭据、会话、限流；account 与 authorization 同时被配置、仓储或用例使用。 | 认证实现转入 `service/authentication`。保留不依赖父 service 的子包边界。账号值规则、授权策略保留具名一级包。现有 user/role 查询与入参先按资源分文件；有真实独立调用方再建资源子包。 | 会话新建与吊销、用户改密、撤权、角色全量替换、保留用户名、权限委派与并发重名按原契约回归；实库核对事务与审计结果。 |
| IAM repository、queries、sqlcgen、enum、testutil 和根 migrations 已有对应位置。 | 只处理确有漂移的文件名、注释和调用示例。公开 JSON、权限键、Goose 迁移、原有表或列不因文件移动而改名。 | 命名 SQL 可在真实 PG prepare，审计游标与列表排序稳定；资源文件能追到测试和 SQL。 |
| Console 的 [handler/access_context.go](../../../src/apps/console/internal/handler/access_context.go) 与 `model/context.go` 使用不同文件词根，探针已独立。 | HTTP 模型文件对齐为 `model/access_context.go`。检查 Context 方法及类型从调用处能否区分授权上下文和 Go 的 context，需要时调整私有调用名。保留 bootstrap、config、router、handler、model 这五个位置。 | 同一账号和权限下访问上下文响应字段一致；失效会话、缺权及 IAM 不可达仍可区分。沿用现有探针及启动预检。 |

## 四、Ingest 的包与文件迁移表

| 当前目录或文件 | 目标归属 | 实施要点 |
|---|---|---|
| config、connection/{kafka,clickhouse}、enum | 原位保留 | config 实际读取协议选项；连接配置包保持可单独导入。Kafka 来源端凭据、平台发布端、消费组和写入确认分别归原业务。配置名、默认值及部署注入在本批只做对照。 |
| handler、model、router、service 中的 inputs、parsing_rules、revisions、extract、event_schema | 各层按数据接入、解析规则、规则修订、事件目录归档 | 顺着调用点检查 extract 属于规则提取还是设备接收，再按真实资源命名。已有资源文件沿用。handler 绑定 HTTP；仅把有业务判断、并发版本条件或跨资源编排的操作收进用例。避免把每条 Store 调用包一层。 |
| validation/{parsing_rule_text,samples,parsing_rule_verification} | `parsingrule/` 下分为字段约束、样本约束和验证摘要 | 把输入限制与验证摘要类型分别放到清楚命名的文件。HTTP 请求整体字节预算在请求边界使用，规则保存与试算复用同一份样本限额。保留字段级错误码、样本索引、摘要 JSON 与时间语义。 |
| parser、normalizer | `parsingrule/parser`、`parsingrule/normalizer` | 同步移动语料、基准、fuzz seeds 与相对路径。normalizer 可引用解析器及规则叶子类型。根 parsingrule 若被子包导入，只放定义、约束和验证结果；组装编译器的调用保留在相应执行包，避免父子互相导入。 |
| input、bootstrap/input_refresh.go | input 的接入视图与刷新职责 | 原 [Load](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/input/refresh/refresher.go) 直接引用 repository 和 observation，两者已依赖 input。将 LoadInputs 和参与/确认操作从 bootstrap 注入刷新器；沿用 `input.Snapshot` 等所有者类型。也可把调度放独立的 `input/refresh` 子包以维持单向导入，优先选择已有函数与最少新增接口的方案。 |
| observation、channel/{httpchannel,kafkachannel,syslogchannel} | `input/observation`、`input/channel/<protocol package>` | 统计属于接入实例，仍可从流水线取已确认计数；设备 HTTP 和管理 API 使用原有分类及认证。协议子包负责分帧、接收和协议确认。同步协议测试及三种接入的就绪、切换、停用和失败路径。 |
| pipeline、publish、eventwriter | `pipeline/`、`pipeline/publish/`、`eventwriter/` | publish 已实现 pipeline 声明的发布接口，仍由 bootstrap 构造后注入；父包不能反向导入 Kafka 实现。明确 Kafka 发布成功、ClickHouse 写入成功及位移确认三个时间点。校正 publish/kafka.go 中 recordDeliveryTimeout 的复制注释，分别说明交付预算和关停刷新预算。 |
| bootstrap/audit_delivery.go、repository/audit_outbox.go | `service/audit_delivery.go` 和现有 repository | 启动器拥有定时运行与取消，投递用例处理 IAM 确认、永久拒绝与恢复诊断，仓储继续负责队列读取和原子写入。测试从实际派发入口核对首次故障、恢复、取消及幂等。 |
| repository/{input_loader,inputs,parsing_rules,parsing_rule_revisions}、queries、sqlcgen、repository/event | 原存储边界 | 接入快照加载仍按批查询，复用单次加载内已编译的规则；修正 `input_loader.go` 中指同一资源的旧错误文字 `read sources`。保留协议原始来源、源字段等真正表示 source 的术语。隔离 PG 查询与 ClickHouse 投影、写入和回查。 |
| schema/events、migrations/{postgresql,clickhouse}、testutil、cmd | 原位保留 | 字段契约继续由所属目录生成。投影描述、SQL 模板、版本与 embed 一起核对；命令及生成脚本从正常入口执行。fixture 随资源所属测试，跨包共享的数据库装配留在 testutil。 |

## 五、仓库级联动与原有修复的回归

- [Go lint](../../../.golangci.yml) 按路径限制导入。调整 router/middleware、service 子包和业务运行包后，核对匹配范围；对移动过的受限包用临时反例验证禁止依赖能被拒绝，再撤掉反例。目录命名和职责是否准确由评审判断。
- [模糊测试矩阵](../../../.github/workflows/ingest-fuzz.yml) 指向 parser 和 Syslog 包；[主 CI](../../../.github/workflows/ci.yml) 指定 pipeline 导出发布语料。按新路径执行对应目标，确认用例有运行且生成非空数据，避免过滤条件匹配零项。核对 sqlc 查询路径、目录生成、投影 embed、构建脚本、容器 COPY、命令帮助和配置示例。
- IAM、Ingest、Console README 应写明实际目录、特殊包调用方、测试及排障入口。同步[配置说明](../../development/configuration.md)、[安全例外](../../development/security-exceptions.md)、[测试指南](../../development/testing.md)、事件架构和[数据访问指南](../../development/data-access.md)。待实施的路径先写在计划里，每批完成后再替换模块现状说明。共享包 README 与实际目录名逐项对照。
- 上次合并的行为逐项复验：① 事件拒绝和未找到的目标审计可定位；② 服务审计拒绝非空非法标识；③ 空 PATCH 被拒、绑定检查预期版本、解绑可用；④ 令牌轮换区分协议不适用与资源不存在；⑤ 启动预检区分服务缺权与用户缺权；⑥ 持续投递故障与恢复记录各有证据。复用原有用例，详见[已实施记录](../backend-resource-ownership/plan.md)。
- 历史[仓库布局计划](../repository-layout/plan.md)中的 sqlc 模块化及 Web 镜像整改归原计划。引用其问题前重新核对当前入口；本次只同步受影响的路径和验证，不把无关改造混入代码搬迁。

## 六、验证、容量和交付条件

| 路径 | 操作与观察 |
|---|---|
| 结构与命名 | 对每一批运行 `go list -deps -test ./src/...`、`go vet ./src/...`、`make lint-go`，复查旧导入、旧术语、README 链接及生成目录。验收者沿一项资源操作找到四层文件、查询和测试。重点比较重命名是否准确表达创建/更新、单项/全量替换、源值/归一化值。 |
| 构建与契约 | `make config`、`make catalogs`、`make sqlc-check`、`make sqlc-vet`、`make test`、`make build`。若移动了打包输入，用仓库 Compose 文件检查解析后的配置并构建受影响镜像，在隔离环境用原命令启动就绪。构建成功不能代替运行验证。 |
| 存储、认证与重试 | 对已配置的隔离 PG、Redis、Kafka、ClickHouse 执行 `make integration ARGS="--race --clickhouse"`。验证相同用户并发创建、规则过期版本冲突、事务失败不产生成功审计、重复派发仅入账一次。队列空不表示下游恢复，使用实际确认结果。 |
| 接入与写入热路径 | 用原有三协议与同一批语料对照标准事件、分区、顺序。覆盖快照租约到期、刷新确认失败使视图失效、队列满、发布失败、写入后位移未确认、进程取消。保持现有批量与锁边界；规则编译留在快照加载期，不移入逐条接收。逐批检查额外 SQL、额外网络往返及分配变化；同机复跑原基准，出现可重现退化需定位。 |
| 核心旅程 | 按测试指南运行 `make test-e2e ARGS="--clickhouse"`，覆盖现有 auth、ingest、event-field-coverage 套件。验证已授权与拒绝请求、规则创建/试算、绑定和解绑、Kafka 到 ClickHouse 回读。检查生成事件通过锁定的上游 OCSF 校验。 |

实施使用当次拥有的测试数据、主题、消费组和库，失败只清理当次资源。逐批记录提交、命令、通过/跳过项、尚未验证的环境及负责人可追查的失败原因。以代码移动为主的批次可整体回退至前一已验证提交；涉及未预期的持久化或接口差异时停在该批，定位差异后重新审查。所有模块的代码、实际入口、文档和检查一致，再更新索引为已实施。

## 七、实施与验证记录

- IAM 的认证用例、路由中间件和资源处理器已拆分。Console 的访问上下文模型、路由处理器及文档已对齐。Ingest 的接入刷新、协议接收、解析和发布均已迁入对应业务包，数据接入写入与审计投递用例归 service。各阶段的事务、批处理及消息确认顺序沿用原实现。
- 构建与静态检查覆盖 Go 依赖图（含 integration 标签）、vet、lint、Web 类型检查、模块配置和 Compose 配置。Go 与 Web 单元测试、构建、字段目录和 sqlc 生成检查均已通过。sqlc 查询已使用 PostgreSQL 实际预编译。
- 23 个固定样本在基线和新代码下生成的事件逐字节相同，并通过锁定版本的 OCSF 校验。四个模糊测试入口均已实际运行。相同混合 CEF 基准的每次分配次数均为 79。
- 本地使用开发依赖验证，ClickHouse 权限隔离用例需要临时创建用户，接入刷新故障用例需要专用 Redis。完整依赖集成及浏览器验收使用隔离资源，各平台结果可在[交付检查](https://github.com/EayonLee/SecPlexus/pull/113/checks)追溯。
