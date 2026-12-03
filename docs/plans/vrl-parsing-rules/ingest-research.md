# Ingest 数据面与开源复用调研

更新于 2026-12-02。本文记录同行实践和待验证的候选设计。已确认的产品边界见[设计规格](spec.md)，实施范围和决策条件见[实施计划](plan.md)。

## 技术选型及参考实现

整个 Ingest 已选定 Rust。旧 Go 实现用于盘点行为、读取历史性能基线。首条端到端验证路径选天眼 Kafka JSON，随后覆盖 HTTP、Syslog、管理 API 与独立归档进程。比较固定机器和同一批输入下的每秒报文、每秒输出事件、字节吞吐、P99、CPU、RSS、位点恢复和其他来源受热源影响的程度。短报文历史抽测只作参照。[现有容量依据](../event-contract/performance.md)

| 开源依据 | 采用的做法与本地责任 |
| --- | --- |
| [Cargo 工程布局](https://doc.rust-lang.org/cargo/guide/project-layout.html) · [Axum](https://github.com/tokio-rs/axum) · [tracing](https://github.com/tokio-rs/tracing) | 一个应用包，薄命令入口，按业务模块注册路由，共享状态在启动时注入。tracing 输出与平台一致的结构化字段；用户会话和审计仍由 IAM 契约定义。 |
| [Vector Remap 源码](https://github.com/vectordotdev/vector/blob/master/src/transforms/remap.rs) · [Tokio](https://github.com/tokio-rs/tokio) | 直接嵌入官方 VRL 并复用预编译程序。Tokio 用于同时处理许多网络连接，独立限额处理 CPU 计算。Vector 的事件模型不替代平台 OCSF 目录。 |
| [rust-rdkafka 至少一次投递示例](https://github.com/fede1024/rust-rdkafka/blob/master/examples/at_least_once.rs) | 用现成 Kafka 客户端获取投递结果并控制位点。多输出、乱序完成和分区交接按平台约束补测。示例中的处理完成点换成全部必需输出得到确认。 |
| [SQLx](https://github.com/transact-rs/sqlx) · [redis-rs](https://github.com/redis-rs/redis-rs) · [ClickHouse 官方 Rust 客户端](https://github.com/ClickHouse/clickhouse-rs) | SQLx 负责 PostgreSQL 连接、事务、参数化查询与离线校验。redis-rs 接现有租约、限流及观测契约。ClickHouse 客户端负责批次写入和完成反馈；键、投影、幂等与失败处理归 Ingest。 |
| [模板仓库](https://github.com/arhamkhnz/next-shadcn-admin-dashboard) · [Vector Playground](https://playground.vrl.dev/) | 列表、表单、预览采用本地模板。参考 Playground 用事件、脚本和结果调试的任务划分；保存、权限、样例集合以及 OCSF 诊断使用平台契约。 |
| [cargo-fuzz](https://github.com/rust-fuzz/cargo-fuzz) | 迁移设备输入的模糊测试语料并保留最小回归样例。CI 固定工具版本，夜间跑随机输入，普通 PR 跑确定性回归。 |

上游主分支用于定位设计；进入实现时记录核对的 tag 或 commit、crate 版本、所需 feature、原生依赖及许可证，Cargo.lock 固定实际构建。参考内部实现时优先使用已发布的公共库。

## 大型 Rust 服务的工程组织

横向对照超过 20,000 个 GitHub stars 的生产服务，分别核查资源路由、业务扩展和基础设施分层。SecPlexus 的命名规范由实际维护任务决定，Cargo 与 Rust API Guidelines 为语言约束提供依据。

| 源码 | 核对结果与采用范围 |
| --- | --- |
| **Qdrant** [Collection REST 源码](https://github.com/qdrant/qdrant/blob/master/src/actix/api/collections_api.rs) | 在资源文件内声明路由参数、处理器与注册函数。Ingest 按解析规则、数据接入、Event 查询组织 HTTP 代码。 |
| **Meilisearch** [Index 路由与请求模型](https://github.com/meilisearch/meilisearch/blob/main/crates/meilisearch/src/routes/indexes/mod.rs) | 小型请求模型放在资源路由旁，同一个资源的独立文档、搜索、设置操作再拆分。Ingest 先按资源定位，复杂试跑逻辑有独立的业务文件。 |
| **Hyperswitch** [API 模型](https://github.com/juspay/hyperswitch/blob/main/crates/api_models/src/lib.rs) · [仓储](https://github.com/juspay/hyperswitch/blob/main/crates/storage_impl/src/lib.rs) · [Redis 连接层](https://github.com/juspay/hyperswitch/blob/main/crates/redis_interface/src/lib.rs) | 协议模型与数据访问各按资源组织。Redis 连接是可复用能力。Ingest 的连接库封装传输与凭据装配，业务键、查询和交付语义由所有者维护。 |
| **Zed 协作服务** [Axum 入口](https://github.com/zed-industries/zed/blob/main/crates/collab/src/main.rs) · [DB 模块](https://github.com/zed-industries/zed/blob/main/crates/collab/src/db.rs) · [消息定义](https://github.com/zed-industries/zed/blob/main/crates/proto/proto/zed.proto) | CLI/服务启动有明确入口，数据访问归协作服务，RPC 在独立文件中定义。SecPlexus 使用同样的所有权思路，通过现有 HTTP JSON 与版本化定义约束 Go、Rust 和 Web。 |

IAM 现有 Go 代码按认证、用户、角色、审计等资源组织路由和 SQL，并有可复用的权限目录、结果目录和服务客户端。Ingest 延续同样的业务名称和查找方式，Rust 的路由和 SQLx 采用各自生态的实现。跨语言 Redis、IAM 及 SQL 的落地证据分别为 [Redis 键约定](https://redis.io/docs/latest/develop/using-commands/keyspace/)、[OpenAPI 3.1.2](https://spec.openapis.org/oas/v3.1.2.html)、[SQLx 0.9.1 查询宏](https://docs.rs/sqlx/0.9.1/sqlx/macro.query_file_as.html) 和 [SQLx 离线管理](https://github.com/transact-rs/sqlx/blob/v0.9.1/sqlx-cli/README.md)。

Hyperswitch 按路由、业务核心、服务和中间件区分边界。Meilisearch 与 Qdrant 选择不同的模块树。SecPlexus 沿用 IAM 的查找方向，Rust 的 `service/` 集中业务用例，`kafka/` 集中应用级主题和消费者原语。SQLx 为文件查询提供项目根相对路径，短语句也能用内联宏获得同等的编译检查。[Hyperswitch 模块](https://raw.githubusercontent.com/juspay/hyperswitch/main/crates/router/src/lib.rs) · [Meilisearch 模块](https://raw.githubusercontent.com/meilisearch/meilisearch/main/crates/meilisearch/src/lib.rs) · [Qdrant 模块](https://raw.githubusercontent.com/qdrant/qdrant/master/src/main.rs) · [SQLx 文件宏](https://docs.rs/sqlx/latest/sqlx/macro.query_file.html) · [SQLx 内联宏](https://docs.rs/sqlx/latest/sqlx/macro.query.html)

## 同行实践与可落地的能力

| 来源及公开实践 | SecPlexus 候选设计与验收 |
| --- | --- |
| **华为云 SecMaster** 用 Logstash 做外部采集和解析。引擎、连接器和存储管道各有职责，规格同时报告字节速率和给定报文大小下的 EPS。[华为云数据采集](https://support.huaweicloud.com/intl/zh-cn/usermanual-secmaster/secmaster_01_0226.html) | 保留已有的 HTTP、Syslog、Kafka。文件采集、边缘缓冲和新协议优先通过 Vector 或 Fluent Bit 接已有入口。验收转发是否保留报文边界、编码和来源标识，以及断网恢复后的数据对账。 |
| **腾讯云 CLS** 按源分区公布非压缩字节的处理能力，提供加工时延，以及失败函数、语句位置和原始日志。[处理限额](https://cloud.tencent.com/document/product/614/86622) · [加工详情](https://cloud.tencent.com/document/product/614/63954) | 当前已有全局队列限额和原因码。增补热源隔离测试，分别计算待解析输入和待确认输出。出现挤压时，优先用现有来源 ID 或 Kafka 分区限制在途并发与字节。根据冷源延迟决定是否需要来源级配额。 |
| **Elastic** 的 Failure Store 保存失败文档和失败阶段。补救流程先模拟修复，再按解析失败或写入失败选择重放入口。[失败存储](https://www.elastic.co/docs/manage-data/data-store/data-streams/failure-store) · [补救流程](https://www.elastic.co/docs/manage-data/data-store/data-streams/failure-store-recipes) | 当前已有解析诊断和 ClickHouse 写入失败主题。优先让操作员从失败诊断进入规则试跑，能按位点读原 Kafka 记录时直接定位。确需留样时只保存有界、短期且可审计的失败样本。试跑无业务写入，能区分原文过期、无权访问和脚本失败。正式补录另评估部分成功和去重。 |
| **Microsoft Sentinel** 展示连接器接入量、EPS 和最近收包。**Splunk Edge Processor** 按接收、处理、发送阶段采集流量指标。[Sentinel 接入健康](https://learn.microsoft.com/en-us/azure/sentinel/monitor-data-connector-health) · [Splunk 数据路径](https://help.splunk.com/en/data-management/process-data-at-the-edge/use-edge-processors-for-splunk-cloud-platform/how-the-edge-processor-solution-works/how-data-moves-through-the-edge-processor-solution) | 复用现有接入详情和观测存储，把接收、解析成败、Kafka 确认及归档延迟串起来。避免把报文数和输出事件数混为同一指标。用坏脚本、Kafka 阻塞、ClickHouse 积压和断流验证诊断是否可区分。来源级详情与平台聚合指标分别控制基数。 |
| **OpenSearch Data Prepper** 的 Kafka 源可在下游确认后提交位点，未确认时可退回上次已提交位置。[Kafka 源配置](https://docs.opensearch.org/latest/data-prepper/pipelines/configuration/sources/kafka/) | 复用现有位点确认约定。单报文产生多条事件时，等标准事件与失败诊断确认齐全后提交。用部分确认、换规则和重平衡测试输出顺序、事件 ID、隔离和归档对账。 |
| **Amazon Security Lake** 要求第三方自定义源先提供符合指定契约的 OCSF。[自定义源契约](https://docs.aws.amazon.com/security-lake/latest/userguide/custom-sources.html) | 有真实上游已输出 OCSF 时，可用内置直通 VRL 规则解包，继续校验事件类型、字段、时间和平台受管字段。减少重复写映射，仍是一个接入绑定一条规则。以 SecPlexus 锁定的 OCSF 版本验收。 |
| **Splunk Edge Processor** 可在靠近数据源的位置过滤和脱敏，**OpenTelemetry Collector** 支持出口磁盘队列和重启后续传。[Splunk 边缘处理](https://help.splunk.com/en/data-management/process-data-at-the-edge/use-edge-processors-for-splunk-cloud-platform/introduction/about-the-edge-processor-solution) · [OpenTelemetry Collector 可靠性](https://opentelemetry.io/docs/collector/resiliency/) | 在有跨站断网或出域脱敏需求的现场，复用采集器的有界磁盘缓冲以支持续传。按已确认的来源策略过滤可减少上行流量。验收核对安全证据字段、丢弃计数、磁盘满和续传。 |

## 开源复用边界

| 可复用的实现 | 在本项目的使用边界 |
| --- | --- |
| [官方 VRL crate](https://github.com/vectordotdev/vrl#use-vrl) | 直接依赖官方编译和执行。厂商模板以脚本、脱敏样例、预期 OCSF 和失败用例交付，参考 [Vector 流水线测试](https://vector.dev/docs/reference/configuration/unit-tests/)。 |
| [rdkafka](https://docs.rs/rdkafka/0.40.0/rdkafka/) 和 [Tokio 有界通道](https://docs.rs/tokio/latest/tokio/sync/mpsc/) | Rust 实现复用拉取、生产、重平衡、手动提交和有界队列。业务仍负责提交时点、位点对应规则和事件标识。通道限制条数，报文输出规模和来源配额在应用层核算。 |
| [Vector](https://vector.dev/docs/architecture/end-to-end-acknowledgements/) 或 [Fluent Bit](https://docs.fluentbit.io/manual/pipeline/inputs/syslog) | 复用已发布的边缘采集器。Rust 直收 Syslog 时以 [Vector 的 RFC 6587 分帧代码](https://github.com/vectordotdev/vector/blob/master/lib/codecs/src/decoding/framing/octet_counting.rs)作参考，并用实际设备线格式验收。Vector 的 [vector-buffers](https://github.com/vectordotdev/vector/blob/master/lib/vector-buffers/Cargo.toml) 是工作区内部组件，适合参考设计，不作为首选库依赖。 |
| [ClickHouse 原生列式格式](https://clickhouse.com/docs/reference/formats/Native) 和 [Kafka 表引擎](https://clickhouse.com/docs/reference/engines/table-engines/integrations/kafka) | Rust 写入器使用官方客户端和类型化行完成批量写入。对更新编码或引入 Kafka 表引擎的提案单独压测，检查投影、失败隔离、重试、位点和对账。[当前归档](../../../src/apps/ingest/src/archive.rs) · [ClickHouse 仓储](../../../src/apps/ingest/src/repository/event_store.rs) |

## 纳入顺序

1. **先进入原型验收。** 多事件输出、按字节计量、热源隔离、分阶段计数和位点故障对账。先复用现有行为和测试，再补测缺口。
2. **进入近期产品候选。** 失败诊断到原样例试跑、接入健康定位。直通规则按实际 OCSF 上游需求启用。
3. **按现场问题单独评估。** 边缘采集器部署、正式补录和 ClickHouse 编码或表引擎切换。以真实数据、故障结果和维护成本决定。
