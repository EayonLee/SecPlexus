# Ingest 目录迁移顺序

状态：目录迁移已实施。

| 原一级目录 | 现有位置与职责 | 验收范围 |
|---|---|---|
| builtin | 发布规则归模块根 `schema/parsing_rules/`，用于验证这些规则的样本和用例随内容维护 | 安装 SQL 中的稳定 ID 和定义、样本回放、CI 路径及 README |
| parsingrule | 解析、归一化和纯规则约束归内聚的 `service/parsingrule` 子包 | HTTP 模型和仓储目前也导入规则约束。保持纯规则包独立，逐项验证试算和线上执行 |
| input | 协议闭集归 enum，接入运行快照和刷新归 `service/input`；收包、连接选项和持久化观测分别按协议入口、connection 与 repository 的职责拆分 | config 读取凭据名校验，repository 当前返回已编译快照，先明确两侧的输入与输出，防止导入环和重复编译 |
| pipeline | 排队、解析调度、发布确认归 `service/pipeline`；Kafka 发布实现按实际生产者接口装配 | HTTP、Syslog、Kafka 入口和样本试算的调用方，发布失败重试与关停排空 |
| eventwriter | 消费批次和位移确认归 `service/eventwriter`，ClickHouse 写入继续归 `repository/event` | 原命令、bootstrap 装配、写入失败后的重新投递 |

1. 以实施时的工作树为基准，记录现有 Go 导入、embed、CI 包路径及测试语料引用。先加入一级目录约束的失败用例；保留现有命名检查独立验证旧标识符。
2. 按依赖顺序迁移纯规则及发布内容、接入快照与协议、流水线和写入器。逐批更新调用方、运行 Go 包测试与竞态检查。数据库和配置层只依赖其使用的类型，必须排除由父子包相互引用导致的环。
3. 对照测试分层表，跑隔离 PostgreSQL、Kafka、ClickHouse 集成及设备到事件的浏览器回归；核对发布样本、Kafka 确认、写入与提交位移。核查在用文档和工具没有旧路径，再更新 Ingest README、结构指南和计划状态。

## 验证结果

- 一级目录检查在迁移前识别了五个额外目录，迁移后通过。普通测试、Ingest 全包竞态测试及带集成标签的 Go vet 覆盖了迁移后的导入路径。
- 配置离线校验、业务目录导出、迁移边界和 sqlc 生成物对比通过。`make sqlc-vet` 在隔离 PostgreSQL 数据库执行至 Ingest 迁移 00012，并通过实际查询预编译。
- 带 `integration` 标签的 Ingest 测试使用隔离的 PostgreSQL 数据库、Kafka 主题和 ClickHouse 数据库。通过的用例包括内置规则安装与重复迁移、Syslog 线格式回放和 Kafka 规则写入后回读。
- Ingest 全包使用 `-race -tags=integration -count=1` 运行，328 个顶层用例通过，零失败、零跳过。接入刷新在共享测试 Redis 上使用独立租约键，两份用例并发运行也通过。ClickHouse 使用与 CI 同版本的临时实例，Kafka 使用团队测试集群；真实只读账号被拒写时位移未提交，恢复后重投并回读正确，同时通过备份恢复与保留期位移缺口检查。临时实例和数据卷已清理。
- 五条真实浏览器流程通过，覆盖两套天眼模板、HTTP 与 DNS 字段回读、规则和接入创建后的设备推送。详情切换到编辑的回归用例等待编辑页出现“保存”操作后才展开基础配置。
