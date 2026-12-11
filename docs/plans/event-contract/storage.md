# Event 存储

Ingest 将标准 Event 发布到平台 Kafka。独立的 `store-events` 进程批量写入 ClickHouse，确认写成或写入失败主题后，再提交各分区的连续消费位移。Kafka 默认保留 7 天，可通过 `SPX_KAFKA_RETENTION_DAYS` 修改。[启动与配置](../../../src/apps/ingest/README.md#clickhouse-事件存储)

## 表、字段与查询

ClickHouse 保存完整的标准事件 `event_json` 和检索用的类型列。原始报文独立保存。事件 ID 为平台生成的 UUID，对应 OCSF `metadata.uid`。原 Kafka 记录重读时沿用同一事件 ID、类别和发生时间。重新发送一条设备报文仍可能产生新事件。

- 库和表默认为 `spx.events`。引擎为 `ReplacingMergeTree`，排序键是 `(class_uid, event_time, event_id)`。逻辑计数和按 ID 回查在查询中使用 `FINAL`。
- `event_time` 取 OCSF `time`，存储为 UTC 毫秒。固定使用 `toYYYYMM(event_time)` 分区，历史补采进入事件发生月。已写入事件永久保留。
- 通过 `GET /api/v1/ingest/events/{event_id}` 回查。使用 RFC 3339 `from`、`to` 指定最长 31 天的半开时间范围。IAM 要求 `ingest.events.read`，ClickHouse API 账号需要事件表和原文表的 `SELECT`。普通事件回查只查询事件表。查询限制执行时间和线程数，日常列表或扫描场景应实测后再确定索引。

[ClickHouse 分区](https://clickhouse.com/docs/concepts/best-practices/partitioning-keys) · [ClickHouse 的 FINAL 查询](https://clickhouse.com/docs/reference/statements/select/from#final-modifier) · [HTTP 查询参数](https://clickhouse.com/docs/sql-reference/syntax#defining-and-using-query-parameters)

## 字段与数据库漂移控制

[事件字段目录](../../../src/apps/ingest/schema/events/catalog.json) 定义字段语义、类型、单位和枚举。 [物理投影](../../../src/apps/ingest/schema/events/projection.json) 引用目录路径，定义 ClickHouse 列、物理类型和转换。首版迁移使用冻结的 `00001_columns.json` 和 SQL 模板，以及原文表 DDL，并校验三个输入的联合摘要。发布后调整物理结构使用新的前向迁移。

`check-event-store` 使用归档账号检查两个表的结构和 `SELECT`、`INSERT` 权限。发现漂移或无法确认结构时停止写入和提交位移，修复后再用原组继续。

## 原始报文

接入开启留存且符合大小限制时，原文字节先进入专用主题。归档写入 `source_records`，按 UTC 接收月分区，以 `(input_id, received_at, source_record_id)` 排序。事件只保存来源记录定位和留存状态。按接入或事件回查需要独立授权和 IAM 审计，只有未过期的正文可以返回。读取截止时间来自 `expires_at`，物理清理由 ClickHouse TTL 完成。 [原文契约](../ingest-parser-model/spec.md#原文传输查询和保留) · [存储 DDL](../../../src/apps/ingest/migrations/clickhouse/00001_source_records.sql)

## Go 进程与验证

[进程装配](../../../src/apps/ingest/internal/bootstrap/archive.go) 为标准事件和原文分别创建消费组。每个组在自己的批次内写入 ClickHouse，将无效消息的坐标发送到失败主题，收到两边确认后提交处理过的 Kafka 位点。分配变更在批次之间生效。任一步失败时关闭该组的消费者，从 broker 最近确认的位置重建。就绪探针分别报告两组的状态。

[ClickHouse 仓储](../../../src/apps/ingest/internal/repository/eventstore) 使用官方 Go 驱动和 HTTP/TLS。连接池跨批次复用。事件批量插入采用已核验的列类型，省去驱动逐批查询表结构的往返。结构和权限在启动及归档期间定期核对。集成测试使用独占数据库和主题。允许备份演练的部署可开启 `SPX_TEST_CLICKHOUSE_BACKUPS=1`；备份文件由测试存储的回收策略清理。

## 重试与恢复

| 现象 | 操作 |
| --- | --- |
| ClickHouse 暂时无法写入 | 保留未确认批次的消费位移。恢复 ClickHouse 后用原消费组重启，检查积压、最老未写记录和逻辑事件计数。 |
| 单条消息无法投影 | 将稳定原因、阶段、来源主题、分区、位移写入独立失败主题。隔离失败时位移保持未提交。 |
| 已提交位移早于 Kafka 可用位置 | 记录主题、消费组及位点范围，核查已落库的事件和剩余可重放范围，按确认的缺口恢复。 |
| 同版本恢复 | 停止写入器并记录每个分区确认的连续位移。备份事件表、原文表、迁移账本和业务 PostgreSQL。恢复前核对主题身份和实际可消费范围。先撤销恢复库的旧会话，再验证历史事件、接续写入及逻辑计数。 |

[Kafka 归档集成用例](../../../src/apps/ingest/internal/service/archive/archive_integration_test.go) · [物理结构和备份恢复用例](../../../src/apps/ingest/internal/repository/eventstore/store_integration_test.go) · [ClickHouse 备份与恢复](https://clickhouse.com/docs/concepts/features/backup-restore/overview) · [性能验收](performance.md)
