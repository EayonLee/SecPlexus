# Ingest 全模块 Rust 重构与 VRL 解析规则

状态：Rust 与 VRL 基线已批准，跨语言契约与工程细化待实施
更新：2026-12-02
关联：[实施计划](plan.md) · [Ingest 数据面调研](ingest-research.md) · [平台事件契约](../event-contract/spec.md) · [接入与归一化](../ingest-and-normalization/spec.md)

## 重构范围

本次交付用 Rust 完整替换 `src/apps/ingest` 的 Go 实现，包括管理 API、设备接入、VRL 执行、事件校验与查询、Kafka 投递、ClickHouse 写入、接入观测、审计出站和维护命令。发布一个 Ingest 二进制和镜像。服务进程与独立写库进程分别运行同一程序的 `serve` 与 `store-events`。IAM、Console 继续提供现有服务，Web 继续使用 Next.js。调用方通过网络契约与 Ingest 交互。Rust 化和规则模型替换在同一发布边界内完成。

## 产品契约

一条解析规则对应一份 VRL 脚本。每个数据源只绑定一条规则，规则在列表中占一行。同一接入可以收到 HTTP、DNS、网络流量等不同类型的报文，由该规则识别并映射。普通报文中的一条独立日志产出一个 OCSF 事件。设备将多条独立日志打包在同一报文时，规则逐条映射，可产出多条不同类型的 OCSF 事件。单个活动中的 IP、域名、URL 等保留为同一事件的字段。

VRL 是规则唯一的定义和执行方式。JSON、正则、分隔符、键值对等属于脚本处理的输入格式，由 VRL 函数读取。删除解析类型选择、独立提取、可视化分支、字段映射、默认值、备用源和拖拽排序等配置模型。脚本按需要表达条件、字段转换和缺失值处理。HTTP、Syslog、Kafka 仍作为接入协议，由数据接入配置负责。

页面以三个操作为主：贴样例、试跑、保存。首版可选用内置规则或编辑脚本。后续 AI 接入后，用户可从样例与目标描述生成脚本草稿，并在同一位置试跑、修正和保存。

### 内置规则与设备覆盖

内置规则采用「厂商-产品（适用格式或版本）」的名称，名称、厂商和产品均可搜索。当前 Kafka JSON 模板为「奇安信-天眼流量探针（JSON）」，一个设备接入绑定这一条规则，脚本按实收日志给出 HTTP、DNS、TCP、UDP、TLS 等对应事件。360 入口下面的网络与告警子规则用作原始格式和字段语义的核对清单。未取得完整入口报文、设备版本和对照结果的类型标为待验证。NDS V4 Syslog 是独立的线格式，按真实报文验证其适用范围和名称。模板用 `schema/parsing_rules/builtin.json` 登记稳定标识、协议与资源路径，并由目录生成器校验及产生嵌入声明。迁移同步内置版本，变更从新入站位点生效。脚本、脱敏样例及预期输出统一发行。[天眼设备与字段验收矩阵](../skyeye-log-migration/spec.md#交付范围)

## 列表与单页工作台

指定的参考项目使用平铺规则列表，提供名称和日志类型筛选。新建页把样例、脚本与试跑放在一页，字段映射处可选多个类型并把字段铺在同一张表里。页面走查可以确认这些交互，规则运行时如何处理重叠字段和类型未得到验证。SecPlexus 采用平铺列表和就地试跑，直接预览脚本输出的 OCSF 结果。

| 区域 | 内容与交互 |
| --- | --- |
| 规则列表 | 用 `PageHeader`、`ListSurface`、`Toolbar` 和共享表格。名称下最多一行描述，厂商与产品同列，右侧为更新时间和操作。统一按名称、厂商或产品搜索。匹配出的事件类型直接在每条样例的结果中显示。 |
| 基础信息 | 名称、厂商、产品和描述按读写权限显示，短字段并排，描述单独一行。接入侧按名称、厂商及产品选择规则，可打开已保存样例的结果。 |
| 样例与结果 | 左侧粘贴、添加、选择样例。右侧按脚本输出顺序展示该样例的全部事件和诊断。单事件直接显示类型与字段，多事件按类型和序号切换。表格和 JSON 展示所选事件。失败时显示具体脚本位置，或失败事件的序号及 OCSF 字段路径。 |
| VRL 脚本 | 新建、编辑、复制时直接显示在样例下方，与右侧结果相邻。只读详情默认收起脚本。编译错误可聚焦到对应行列。使用一个支持键盘编辑和定位的文本编辑器，先复用项目内组件。 |
| 页面动作 | 「解析样例日志」放在脚本下方，一次检查所有样例。脚本和有效样例齐备后可用，运行中及当前结果有效时置灰。脚本或样例变化后可重新解析。基础信息齐备且当前样例全部通过后可以保存，服务端复算，出现版本冲突时保留草稿。 |

~~~text
‹ 解析规则 / 新建规则                                      [保存规则]
名称 ______________   厂商 __________   产品 __________
描述 __________________________________________________

样例日志                    │ 解析结果
样例列表 / ＋添加样例        │ HTTP 活动 · DNS 活动（多条时切换）
原始报文                    │ 字段结果 · OCSF JSON
VRL 脚本                    │ 选中样例的输出或诊断
脚本编辑器  [解析样例日志]   │
~~~

运维人员在列表找规则、在接入页选规则；规则作者在编辑页调试，两种角色分别验收。列表对照模板 Tasks 的工具栏和 Products 表格，基础信息对照 Product Form，工作区对照 Invoice 实际并列的 Form 和 Preview。模板通过断点改变排列；这里按正文可用宽度切换，并将实时账单预览替换为手动试跑。沿用 Web 的 Card、Field、Table 与语义色；操作列靠左，键盘可从错误跳回脚本或样例。首屏空状态仅留输入、编辑和试跑所需控件，成功只显示一次，部分失败逐项可定位。保留模板许可证。[Invoice 表单和预览源码](https://github.com/arhamkhnz/next-shadcn-admin-dashboard/blob/89f28da674fb847592f46573c8ac6d5ea37e5eb3/src/app/%28main%29/dashboard/invoice/_components/invoice.tsx) · [Web 模板映射](../../../src/apps/web/README.md#selective-template-adoption)

宽屏左边配置输入，右边对照结果，窄窗口按样例、脚本、试跑、结果顺序纵排。超宽内容在表格或编辑器内滚动。使用 [DESIGN.md](../../../DESIGN.md) 的布局、密度和语义状态样式，保持中英文、键盘与明暗主题。结果区直接显示当前样例的事件或诊断，输入变化时在同处标明结果待刷新。

## 业务边界与运行契约

~~~mermaid
flowchart LR
  Sample["网页样例与脚本"] --> Ingest["Ingest · 预览与规则管理"]
  Device["HTTP / Syslog / Kafka"] --> Source["Ingest · 接收与确认"]
  Ingest --> Worker["Rust 模块 · 编译与执行 VRL"]
  Source --> Worker
  Worker --> Event["Ingest · OCSF 契约校验"]
  Event --> Preview["样例结果"]
  Event --> Publish["标准事件流与诊断流"]
~~~

- **VRL 执行模块** 直接依赖官方 Rust crate，提供编译、执行和结构化诊断三个能力。入口接受脚本、文本和受控上下文，与 HTTP、Kafka、数据库和 OCSF 无关。通用执行由 `spx-vrl` 共享 crate 承载，Ingest 保有解析合约、函数白名单及资源预算。预览、保存和实时处理复用同一业务实现。
- **Ingest** 拥有规则、权限、样例、接入、重试、审计及 OCSF 校验。接收端负责认证、协议帧、字符解码和投递确认，脚本输入统一为 UTF-8 `.message` 和版本化受控上下文。上下文按业务需要提供接收时间和来源元信息。样例编辑器收到的文本与同一接入解码后的文本使用同一个输入契约。
- **标准结果** 每份报文的 VRL 根输出可为一个候选对象或非空候选对象数组，Ingest 将两者统一为有序结果。每个对象独立填写一个 `class_uid`，Ingest 按 OCSF 1.10.0 目录逐个校验必填、条件、类型、枚举和平台保留字段，并生成事件标识、接入及规则版本追踪。设备缺少严重程度时可按该类契约显式给出合法的「未知」，时间回退可显式选择受控接收时间。未知格式可由脚本显式产出合法基础事件，或者进入既有诊断流。对象数组的语义参考 Vector Remap，由 SecPlexus 运行契约定义。[平台字段目录](../../../src/apps/ingest/schema/events/event-contract.json) · [OCSF 1.10.0 基础事件](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/base_event.json) · [Vector 多事件输出](https://vector.dev/docs/reference/configuration/transforms/remap/#emitting-multiple-log-events)
- **输出与投递** 整份报文执行失败、输出为空或超过上限时，记录报文级诊断。对象数组中的候选独立校验，合规项可入库，失败项按原数组位置记录诊断。Kafka 的每个输出使用原报文的稳定来源标识和输出序号派生独立标识，重试时保持相同顺序和标识。该位点的标准事件和诊断全部确认后才能提交位点，已有下游去重仍适用于部分投递后重试。
- **验证一致性** 网页试跑、保存复核、内置规则验收和实际接收调用同一执行与校验链路。保存样例的全部输出须通过验证，脚本试跑覆盖的事件类型由实跑结果给出。前端用当次输入快照匹配试跑响应，即使快速编辑或结果晚到，也能正确判断是否需要重跑。保存时服务端对提交内容复算，按乐观版本与审计出站记录一起提交。

## 执行引擎

在 Rust 进程中直接编译和运行 VRL。当前共享执行器锁定官方 `vrl 0.38.0`。后续更新先通过语料、容量与供应链检查，再随工具链及依赖锁文件发布。执行契约版本涵盖引擎版本、允许函数、输入和输出语义。[官方 VRL](https://github.com/vectordotdev/vrl) · [编译入口](https://docs.rs/vrl/0.38.0/vrl/compiler/fn.compile.html) · [Vector Remap 实现](https://github.com/vectordotdev/vector/blob/master/src/transforms/remap.rs)

| 决策 | 行为与验证 |
| --- | --- |
| 编译和执行 | 保存前验证脚本，实时处理时按不可变的规则 ID 与版本缓存编译产物。同一进程的执行契约由二进制固定，Kafka 旧位点使用原快照版本。缓存目标为 128 条，单份源码仍受脚本字节上限约束。同键并发初始化合并，失败按下一次请求重试。每份报文建立独立执行状态。 |
| 资源隔离 | Tokio 驱动网络 I/O，编译与执行在有界 CPU 工作线程上运行，草稿和实时处理分别限流。提交前核算输入和缓存，限制脚本、嵌套、可用函数和输出膨胀。禁用读取环境、文件、网络和非确定性时间或随机值的能力，仅暴露受控上下文。 |
| 执行期限 | 同步计算开始后，异步请求超时不能终止其线程。原型必须实证昂贵脚本的执行上界和内存峰值，包括构造输出期间；仅在返回后检查输出长度并不足够。若所选函数集和限制不能约束风险，收窄能力，或对需要硬中断的路径验证同一 Rust 构建的进程隔离后再开放。超时期间执行仍计入并发额度。[Tokio 阻塞任务的取消边界](https://docs.rs/tokio/latest/tokio/task/fn.spawn_blocking.html) |
| 错误归属 | 语法、无效候选及确定性的超限给出稳定错误码与位置。依赖故障、服务过载按协议暂停或重试，超时重试要区分系统拥塞与可复现的单报文问题。以来源、规则版本和位点定位，指标按有限的原因码聚合。 |

### 报文大小和队列预算

- **报文大小限制**决定一份完整报文能否进入解析。HTTP 请求体、Syslog 单帧和样例单条上限有部署级默认值及配置入口。按实际设备报文大小调整，并核对反向代理、Kafka 的限制及试跑能接收的单条大小。样例批次仍有独立的总字节预算。
- **队列字节预算**决定同一实例可同时持有多少数据。输入、脚本输出和待发布数据按实际占用核算。预算耗尽时按协议暂停、要求重试或计数丢弃，已读到的报文保持完整。
- **超限时按整份报文处理。** HTTP 请求体超限明确返回 413。Syslog 超限记录来源和计数，已知时记录原始长度。TCP 按协议边界丢弃超长帧或关闭该连接，避免把报文余段当成下一条日志。UDP 无法要求重传。Kafka 已读取完整记录但超过业务配置时，先确认带原记录位置的诊断，再提交位点。若受 broker 或客户端限制而未取得记录，保留位点并告警。脚本输出超限同样记录诊断，保留原报文关联。截断内容不作为标准事件发布。

现有根模板中的 HTTP 请求上限为 10 MiB，在途输入预算为 64 MiB；现有 Syslog 的 64 KiB 边界写在代码中。新实现保留前两项的现有配置语义，将 Syslog 单帧和每条试跑样例分别开放为部署参数，建议初始值均为 64 KiB。用边界值减一、等于边界、边界加一及实际长报文验证。两端上限不同时，运维预检说明是哪一层拒绝，管理界面避免把阈值放进每条规则。

## 持久化设计

| 对象 | 新契约与切换处理 |
| --- | --- |
| `ingest.parsing_rules` | 同名重建，每条规则一行。保存新 ID、规范化唯一名称、厂商、产品、描述、内置标志及模板协议约束、`vrl_source text`、有序样例 `samples text[]`、并发版本号及时间。试跑结果按请求计算，规则行直接提供完整可编辑内容。 |
| `ingest.inputs` | 接入设置、凭证和来源 ID 继续使用，旧 `parsing_rule_id` 绑定清空并重建外键。切换期间相关接入停用，重新选择已验证的 VRL 规则后恢复。规则删除限制仍被数据源引用的实体，外键兜底并发绑定与删除。 |
| `ingest.kafka_execution_boundaries` | 清除旧边界和 `parsing_rule_definition`。新版在实际生效的位点边界写入来源版本与必要上下文、规则 ID 与版本、当时的 VRL 源码及执行契约版本。Kafka 重试可直接读取快照，即使规则已编辑或已删除也能得到同一含义。 |
| 位点、审计及标准事件 | `ingest.kafka_partition_heads`、Kafka 已提交位点、`ingest.audit_outbox`、已有 OCSF 事件和独立模块数据继续承担原有职责。历史事件仍能展示自身的规则 ID 和版本，规则已删除时显示无详情。试算、脚本与规则的旧表、DDL 分支、安装数据和回填逻辑按实施清单删除。 |

运行数据继续使用现有的 Kafka 边界记录模式。只在规则或来源配置实际切换时为受影响的分区写快照，空间主要由脚本大小、变更频率和分区数决定。首版直接存快照文本，避免新脚本表、关联查询和回收任务。通过首轮实测核对空间开销。按 `(input_id, partition, first_offset)` 查最近生效边界，保持现有对重试位点与提交的控制。规则列表保留名称唯一索引和有界查询。规则保存按版本更新，使规则和审计在同一事务提交或回滚。

Ingest 二进制锁定 VRL 执行版本。将来更换引擎时，重新验证在用脚本，并根据 Kafka 快照版本确认待重试区间的执行结果。待重试区间仍受不同执行语义影响时，先排空该区间再升级。

## API 与 AI

规则资源继续归 Ingest，使用原 `/api/v1/ingest/parsing-rules` 命名空间。CRUD 请求改用 `vrl_source`、样例和基础信息。草稿试跑统一为 `POST /preview`，已保存规则使用 `GET /{id}/preview`，二者相对于规则资源路径。两种预览都按样例分组返回，每组包含有序的事件和诊断，单事件同样放在所属样例组内。草稿试跑使用规则写权限，已保存样例的预览使用规则读权限。删除旧 `/parse-samples`、旧 `/validate` 及其响应模型。旧字段报参数错误。样例维持每规则 1–50 条，单条默认 64 KiB UTF-8，可随生产报文上限调整。脚本、样例批次和请求总量的初始限制由原型确定。

AI 功能依赖平台 `llm-gateway`，由它管理模型调用和凭证。接入后，用户授权发送样例和目标描述，AI 只返回 VRL 草稿和可选修改摘要。样例按不可信输入处理。AI 生成的脚本走同一编译、试跑、OCSF 校验和人工保存流程。自动接入、保存或发布不属于 AI 功能。规则执行和事件入库无模型依赖。[技术架构](../../design/architecture/02-technical-architecture.md)

## 跨语言契约与共享实现

按业务所有权维护权威定义，按 Go、Rust、TypeScript 各自的工具链生成声明或验证消费端。权威定义随仓库版本发布。调用者使用原生类型和客户端。共享契约包括必须在服务、数据库、部署工具或测试之间保持一致的值、格式及其含义。局部常量由实际使用的业务模块维护。[Redis 键与过期](https://redis.io/docs/latest/develop/using-commands/keyspace/) · [OpenAPI 3.1.2](https://spec.openapis.org/oas/v3.1.2.html)

| 契约 | 权威位置 | 消费与校验 |
| --- | --- | --- |
| HTTP 结果与请求关联 | `src/packages/contracts/error-codes.json` 和平台 HTTP 响应约定 | 用现有目录生成入口派生 Rust、Go、Web 的结果码、状态与默认消息。用同一组样例校验 `code`、`message`、`data`、`request_id`、字段错误、204 和设备推送确认协议。 |
| IAM 权限动作 | IAM 现有 `internal/authorization/permissions.json` | 生成三端可直接导入的动作标识。服务凭据允许的动作、路由实际要求的动作、预检所需动作都接受目录和覆盖校验。权限等级与策略的最终决定由 IAM 服务做出。 |
| IAM 服务 HTTP | IAM 拥有的 `schema/service/openapi.yaml`，采用 OpenAPI 3.1.2，先覆盖服务授权、审计投递和权限目录。保留仓库现有 HTTP JSON，规范用于校验接口与客户端 | Go、Rust 对同一组请求和响应 fixtures 校验。文档声明 HTTP 方法、请求/响应、服务凭据、原始会话及 CSRF 语义、失败分类与幂等边界。以真实 IAM 补测实际拒绝、权限撤销与审计投递。 |
| Redis 键和值 | 所有者的 `schema/redis-keys.json`。先覆盖 IAM 登录桶、Ingest 限流和流量桶 | 每项有稳定名称、模板、参数的编码与单位、Redis 数据结构、必需字段、计数单位、TTL 或过期公式、写入者。生成有实际消费者的类型化构造函数，生产代码与清理测试共用。用真实 Redis 验证多个实例写入、读回和过期。 |
| 事件、Kafka 资源及枚举 | Ingest 的 Event 目录、版本化消息契约与接入协议定义 | OCSF 字段和版本沿用现有目录。平台事件与失败主题、归档消费组与消息键从同一命名约定派生。接入协议的 Rust 枚举、Web Schema 和 PostgreSQL `CHECK` 校验同一闭集。Go 或 Node 测试工具使用相同资源命名定义。部署的 broker 地址、凭据和命名空间仍来自配置。 |
| 共享配置与运行日志 | 平台配置及观测指南、各模块 YAML、跨语言用例 | 配置先解析 YAML，再展开环境变量标量并绑定服务结构。配置错误在显示与调试输出中均省略原值。对齐共有环境变量、分组、单位、缺省与空值语义、UTC、请求关联字段、日志等级、脱敏与 stdout/文件轮转。各模块 YAML 声明其生效默认值。根 `.env.example` 是部署索引，经检查与 YAML、启动注入和 Compose 一致。 |

- 优先扩展 `scripts/generate-catalogs.mjs` 的现有清单和漂移检查，合并 Rust 结果码生成入口。生成产物只由工具更新，跟随权威定义变更。Redis、主题和枚举采用同样的所有者及漂移规则；先有消费者，再增加对应语言的输出。复杂语义用契约 fixture 校验，无需让生成器承担业务逻辑。
- Redis 键先保留正在使用的字节级命名。IAM 登录桶使用现有摘要编码，Ingest 流量桶的分钟为 UTC Unix 秒整除 60。明确报文、候选和事件的计量单位。补齐已有 `partial` 指标的生产、存储和读取链路。每条报文的解析结果按全成功、部分成功或失败记一次；接收、确认和输出事件量分别对账。由实际现有行为和归类规则复核未分类计数。
- 规则管理的 JSON 返回和设备的 `accepted`、`rejected`、`Retry-After` 同为各自明确的契约。端到端执行的脚本、协议载荷以及安全性要求由各自服务定义。已有跨语言契约可用仓库内的版本化文件与 fixtures 管理；运行时需要跨部署协商 schema 版本时，再评估外部 Registry。[Kafka schema 与 topic 的边界](https://docs.confluent.io/platform/current/schema-registry/fundamentals/index.html#schemas-subjects-and-topics)
- `src/packages/rust` 按已被调用的能力提供 `config`、`http`、`logging`、`connections`、`iam-client` 和 `vrl`。`spx-connections` 按 Cargo feature 提供 SQLx、redis-rs、rust-rdkafka、ClickHouse 官方客户端的连接装配和 TLS，返回原生驱动类型。数据库对象、SQL、事务、键、队列及交付策略归业务所有者。连接在进程启动时装配，PostgreSQL 会话固定 UTC，Redis 的业务重试由使用者根据确认状态决定。
- Go 与 Rust IAM 客户端由相同职责定位，Rust 目录采用 `iam-client`，Cargo 包名为 `spx-iam-client`，导入名为 `spx_iam_client`。Rust 库内用 `client.rs` 维护 HTTP 客户端和连接策略、`authorization.rs` 维护授权与服务动作预检、`audit.rs` 维护投递、`types.rs` 维护共享协议对象。对齐超时、响应限制、重定向、服务凭据和原始会话传递、响应码与正文校验、请求关联、审计状态分类。使用类型化审计事件及稳定事件 ID，调用方负责出箱与重投。允许 Rust 使用自身的错误类型、异步模型和驱动。

## Ingest 目录与职责

项目选择 Cargo 原生布局。Rust 源文件、模块和目录使用 `snake_case`，类型使用 `UpperCamelCase`，常量使用 `SCREAMING_SNAKE_CASE`。Cargo 包名用 `spx-<capability>`，包所在多词目录用 `kebab-case`。协议字段、URL、权限值和数据库标识按其公开契约命名。路由按业务资源注册，仓储按持久化对象命名。保留一个 Ingest 应用 crate，按明确的职责或调用边界拆文件。[Cargo 布局](https://doc.rust-lang.org/cargo/guide/project-layout.html) · [Rust 命名惯例](https://rust-lang.github.io/api-guidelines/naming.html) · [开源项目对照](ingest-research.md#大型-rust-服务的工程组织)

~~~text
src/
  apps/
    iam/             身份、权限、会话和审计服务，拥有 IAM 协议定义
    console/         安全运营入口与必要的业务聚合
    ingest/          日志接入、解析规则、事件交付与存储
    web/             页面、同源代理、模块 API 调用与本地化
  packages/
    contracts/       平台通用、与语言无关的定义
    go/              Go 可复用实现及生成声明
    rust/            Rust 可复用 crate 及生成声明
~~~

应用 `service/` 统一承载业务，`kafka/` 负责本应用的 Kafka 资源、交接和身份。Kafka 连接与 TLS 位于共享 crate。

平台通用定义进入 `packages/contracts`，各模块的公开语义仍由相应模块拥有。由 [共享实现目录](../../../src/packages/README.md) 与生成清单提供统一入口，写明权威路径、维护者、消费者和检查命令。Web 的消费类型位于所属模块 API，数据库定义与迁移保留在数据所有者。模块间通过公开接口、消息与生成声明协作。

下表为实施后的查找路径。父模块声明子模块，默认私有。优先在同一资源文件内聚拢路由及简单 DTO，遇到独立业务行为或独立协议边界再拆子文件。按实际调用选择 `pub(super)`、`pub(crate)` 或对二进制/外部真实消费者需要的 `pub`。

| 找什么 | 目标路径 | 职责边界 |
| --- | --- | --- |
| 子命令和进程生命周期 | `src/main.rs`、`src/lib.rs`、`src/startup/{receive,archive}.rs` | CLI 分发、库入口、依赖装配与退出。接收与归档按角色启动，预检调用同一配置装配逻辑。持续后台工作归对应业务模块。 |
| 配置和资源预算 | `src/config.rs`、`src/config/{inputs,kafka,parsing,archive}.rs`、模块根 `config.yaml` | 模块 YAML 绑定、角色选项、共享连接配置和接入/归档资源校验。协议设置可随职责拆子文件。一次加载后向内传递已校验的类型。 |
| 路由和 HTTP 结果 | `src/api.rs`、`src/api/{parsing_rules,inputs,events,device_events,auth,response}.rs` | 一个 Axum Router 汇总资源路由，资源文件包含路由、处理器及小型 DTO。管理授权、设备令牌和探针各有入口。HTTP 层完成绑定及标准结果映射，调用业务类型和仓储。Axum 框架拒绝也使用共享结果码，设备发送者保留批量确认契约。 |
| VRL 规则、样例试跑和内置内容 | `src/parsing_rules.rs`、`src/parsing_rules/{vrl,preview,builtin}.rs`、`src/cli/check_rule.rs` | 管理用例及校验、Ingest 的 VRL 输入输出、平台目录验收与预览结果、内置模板装配；`check-rule` 调同一业务能力。通用编译执行由共享 `spx-vrl` 提供。 |
| 数据接入和报文处理 | `src/inputs.rs`、`src/inputs/{model,configuration,receive,kafka_record}.rs` | 管理用例、数据接入模型和协议专用设置、在线解析与发布、Kafka 报文稳定身份及有序输出。协议字段与仓储行型和 HTTP DTO 在边界转换。 |
| 监听、消费者和分区交接 | `src/sources.rs`、`src/sources/{syslog,kafka}.rs`、`src/kafka.rs` 与 `src/kafka/assignment.rs`、`src/kafka/admin.rs` | 启停及刷新、Syslog 分帧与 Kafka 拉取、共享的分区租约/交接、主题管理与诊断命令。设备 HTTP 请求从 `api/device_events.rs` 进入同一个接收能力。 |
| Event 语义、归档和回查 | `src/events.rs`、`src/archive.rs`、`src/repository/event_store.rs` | OCSF 目录及候选校验、Kafka 消费/确认协调、ClickHouse 投影/类型/DDL 校验/批量写与回查。每个文件的业务身份和调用方向明确。 |
| PostgreSQL、审计和观测 | `src/repository.rs`、`src/repository/{parsing_rules,inputs,kafka,audit}.rs`、`src/audit_delivery.rs`、`src/observation.rs`、`src/observation/{rate_limit,traffic}.rs` | PostgreSQL 查询及事务、出箱投递与重试、Redis 限流与流量统计。只有 HTTP 层决定响应体。审计事实随业务事务提交，投递重用原标识。 |
| 版本化定义、SQL、测试 | `schema/{events,parsing_rules}/`、`schema/redis-keys.json`、`sql/queries/<resource>/`、`.sqlx/`、`migrations/{pg,clickhouse}/`、`tests/` | 语义定义、规则脚本和语料、命名查询、SQLx 元数据、版本化 DDL、公开入口和真实组件回归。查询和仓储资源名对应。重命名时同步 `include_str!`、打包、脚本、测试与文档。 |

管理调用从 `api` 进入所属业务能力，再由仓储完成持久化；简单只读查询可以在处理器绑定后直接调用仓储。在线接入从 HTTP 或 `sources` 进入接收能力，复用 VRL 和事件校验。归档以 Kafka 的确认和 ClickHouse 的结果为边界。App 模块依赖共享库，库对业务模块保持独立。已有依赖可直接传递，新增 trait 需要真实的替换或测试边界。

## SQL、注释和工程约束

- PostgreSQL 复杂或跨多表的稳定业务 SQL 放在所属应用的 `sql/queries/<resource>/`，文件名为操作与对象，例如 `parsing_rules/list_rules.sql`。显式列出业务列和 `RETURNING` 列，使用 `$1`、`$2` 参数，按结果类型使用 SQLx `query_file_as!`、`query_file_scalar!` 或 `query_file!`。短单语句在仓储就地使用 `query!`。连接探针和固定事务命令可内联。必须动态组成的查询使用 `QueryBuilder` 和绑定参数，动态标识符使用封闭集合及驱动类型。事件按时间/事件 ID 有界回查，ClickHouse 投影和 DDL 从 Event 权威定义校验。
- 仓储返回数据库行或业务读模型，HTTP DTO 在接口层转换。只在真实事务范围内取得锁。规则版本检查、接入换绑、Kafka 位点快照和审计 outbox 记录锁及失败后的状态。保留有界管理列表的分页语义；按增长排序的历史数据用游标。带代表规模检查查询计划、行数、锁等待和重试，先实现一致的列表和计数条件再评估查询优化。
- 把目录、命名、归属、SQLx 元数据、落地测试及注释长期规则写入 `AGENTS.md` 的 Rust 服务节，对应更新开发指南与模块 README。用 `//!` 写模块职责和依赖入口，公共对象、方法、非显而易见的字段用 `///` 说明用途、单位、合法值、所有权、失败和重试。适用时写 `# Errors`、`# Panics`、`# Safety` 和可运行示例。函数内部注释解释位点、授权、缓冲、事务和并发不变量。用 `missing_docs`、rustdoc、fmt 和 Clippy 的 CI 入口检查。
- `config.yaml`、`.env.example`、源码启动、Compose 及安装文档用同一套部署词汇。日志、HTTP、中间件和加载错误遵循平台约定。日志包括稳定事件名、级别、请求 ID、服务/动作、耗时和结果，字段以可对账的真实状态为准。技术选型的版本、构建 feature、CA/TLS 方式、原生依赖、目标平台与许可证由锁文件和开发指南共同记录。[SQLx 查询文件宏](https://docs.rs/sqlx/0.9.1/sqlx/macro.query_file_as.html) · [SQLx CLI](https://github.com/transact-rs/sqlx/blob/v0.9.1/sqlx-cli/README.md) · [Rust API 文档](https://rust-lang.github.io/api-guidelines/documentation.html)

各语言的公共实现采用同一维护入口按顺序检查契约、连接、运行角色和业务存储。运行路径用类型化错误携带失败原因，在决定返回、重试或告警的层记录一次。复用 Axum/Tower、Tokio、tracing 和原生客户端的超时/关闭行为。构建工具、预检与运行代码的参数含义写进同一模块 README，根文档保留入口链接。

## 验收

- 同一 JSON 天眼规则、同一 Kafka 数据源可产出多种 OCSF 事件。规则列表和接入选择器均只出现该规则一条。独立的 Syslog 输入格式以真实样例验证，同样采用 VRL。已交付格式按原验收证据逐类比对字段和实收，缺乏代表样例的类型明确列入缺口。
- 另用明确打包多条独立日志的报文验证单条输入产出多事件，核对预览、字段、类型、失败项位置和 Kafka 重试后的事件标识。用单条多字段日志验证它仍对应一条事件。
- 用户在单页完成贴样例、试跑、定位错误和保存，改动后可一眼判断结果是否有效。查看、复制、编辑及接入选择使用同一套字段和术语。
- 全栈仅有一套执行路径。新环境直接由新基线建立。旧规则和绑定一次性退役，旧请求、旧表结构、旧脚本内容和旧配置启动路径均无法再使用。
- 以真实协议、混合日志和接入规模证明预览与实际事件一致，验证位点、故障和恢复，执行性能门槛见[实施计划](plan.md)。
