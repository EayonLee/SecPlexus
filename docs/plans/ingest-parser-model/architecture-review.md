# Ingest 架构与发布复核

本页对照[解析规则规格](spec.md)检查运行边界和交付风险。实测结果见[实施计划](plan.md#发布验收记录)，安装、配置和排障入口见 [Ingest README](../../../src/apps/ingest/README.md)。

## 模型与标准

| 决策 | 实现与验证 |
| --- | --- |
| 一条接入绑定一条规则，一条记录可以输出多个 OCSF 事件 | 规则拥有解析器、补充字段和按 OCSF 类组织的映射。预览、保存复核和实时接入使用同一规则契约。已准备的 Kafka 位点冻结定义及元信息。 [规则实现](../../../src/apps/ingest/internal/service/parsingrule/definition.go) · [位点事务](../../../src/apps/ingest/internal/repository/kafka_execution.go) |
| 保持解析实现可扩展 | JSON 中的 `parser.type` 声明解析方式，Go 使用解析类型常量并校验同一对象中的配置。规则、接入、归档和公共执行预算使用业务命名。VRL 适配器把引擎错误映射到由 Ingest 拥有的编译诊断，新增解析类型时应定义自己的输入和候选输出。 [Vector 解码器实现](https://github.com/vectordotdev/vector/blob/v0.50.0/lib/codecs/src/decoding/mod.rs#L226-L311) |
| 以 OCSF 1.10.0 为标准，以运营任务确定推荐字段 | 内置清单声明解析器类型及样例，规则执行和上游 Schema 两层验证。HTTP 和 DNS 映射在输出连接对象时包含上游必填的 `direction_id`，脚本提供的 `0` 对应上游的未知方向。 [内置内容](../../../src/apps/ingest/schema/parsing_rules) · [OCSF Connection Info](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/network_connection_info.json) |
| 区分授权内的原始报文和标准事件 | 原文存储按接入、接收时间和来源记录 ID 点查。标准归档拒绝带 `raw_data` 的事件。读取或下载在 IAM 记录已授权用户、会话、决定和结果；加载失败可用请求号区分 ClickHouse、Redis 和 IAM。 [存储与回查](../event-contract/storage.md) · [审计与运行日志](../../development/observability.md) · [OWASP 日志规范](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html) |

## 接收、确认与恢复

- 外部 Kafka 使用本地首次准备时间。常用路径在既有分区准备事务写入时间、水位和执行快照。确认不明时，原位点重试复用时间、身份和快照。较早的缓冲副本须有 broker 已确认位点的证据。手动回拨需要单独决定重放范围。 [Kafka 消费](../../../src/apps/ingest/internal/service/ingestion/kafka_source.go) · [franz-go 位点提交](https://pkg.go.dev/github.com/twmb/franz-go/pkg/kgo#Client.CommitRecords)
- 启用留存后，原文先获得平台 Kafka 确认，再发布关联事件或诊断。归档把合批目标和单条接纳上限分开，有效数据写入 ClickHouse，坏记录用无正文诊断隔离。确认写入或隔离后才提交该批位点。投递及隔离失败保留未确认位点。Syslog 没有应用层确认，部署需按消息丢失容忍度选择输入协议。 [归档](../../../src/apps/ingest/internal/service/archive/archive.go) · [Vector 交付确认](https://vector.dev/docs/architecture/end-to-end-acknowledgements/)
- 事件与原文使用 ClickHouse 去重键，重投可能有多份物理行，点查使用 `FINAL` 取得同一逻辑记录。原文读取即时限制到期时间，后台 TTL 处理磁盘清理。逻辑读正确性与物理删除周期各自验收。 [ClickHouse 去重](https://clickhouse.com/docs/guides/replacing-merge-tree) · [ClickHouse TTL](https://clickhouse.com/docs/guides/developer/ttl)

## 发布前仍需验证

| 风险 | 验收要求 |
| --- | --- |
| 分区热路径与重平衡 | 外部 Kafka 每条记录仍需 PostgreSQL 分区锁和 broker 提交。按目标分区数测锁等待、延迟、每分区吞吐和积压恢复。强制双副本重平衡、部分发布成功和响应丢失时，核对连续可确认位点及逻辑输出。 |
| 进程资源预算 | 统计预取、并行接收、候选序列化和原文编码的峰值 RSS。引擎执行使用协作式期限，输出大小检查发生在执行后。单条预算与微基准不能代替混合长报文的长稳测试。 |
| ClickHouse 规模 | 点查路径按事件时间范围和 UUID 过滤。以目标数据量核对扫描行数、归档积压和 TTL 物理清理。库内事件数量、原文比例和保留期限决定磁盘预算。 |
| 网络、凭据与故障观测 | 外部 Kafka 的命名凭据限定配置的 bootstrap broker。Kafka 广告地址的访问控制由部署网络与 TLS 策略承担。分别演练跨副本授权、实际受限账号、Broker 和存储故障、Redis 观测失联及审计积压。 |
| 协议配置与回压 | 管理接口仍平铺协议输入，持久化专用配置使用 JSONB。实际扩展协议需要先明确其参数校验与运行类型，避免在接收路径增加动态键读取。HTTP 按进程内存预算降低有效并发，即使配置文件给出较高的请求数。 |
| 现场语料 | 内置夹具验证已声明格式与映射。支持承诺按设备型号、固件、协议和实际报文逐一验收。 |

[部署架构](../../design/architecture/03-deployment-architecture.md) · [验证策略](../../development/testing.md)
