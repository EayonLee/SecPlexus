# Ingest 事件契约、存储与性能复审

## AiSOC 的标准字段

只读查看了规则列表及已保存规则的编辑器。VRL 示例输出包含 `alarm_id`、`alarm_name`、`alarm_level`。标准字段选项包括 `raw_event`、`src_ip`、`dst_ip`、`request_method`、`request_url` 和 `event_title`。能看到 `create_time → event_create_time`、`alarm_id → parent_id` 等映射。搜索 `class_uid`、`category_uid`、`severity_id` 均显示暂无数据。

这条规则的配置层使用自定义扁平字段。浏览器证据限于可见规则、目录和示例。判断最终事件是否符合 OCSF 仍需可导出的真实事件、所声明的版本及独立校验。

## OCSF 与分析字段

SecPlexus 使用 [OCSF 1.10.0 固定提交](https://github.com/ocsf/ocsf-schema/commit/2d209039d9c476ab76e83fb58b6f99374d40a994)。上游定义标准属性的路径、类型、枚举、基数和 required / recommended / optional。项目单独维护 `recommended_mapping_paths` 指导规则作者，平台来源元数据放在 `metadata.spx`。`class_uid` 表示事件类，`activity_id` 表示类内活动，`type_uid` 表示二者组成的事件类型。修改任何标准属性前先检查事件类、继承的对象、条件约束和可选 profile。[OCSF 框架说明](https://github.com/ocsf/ocsf-docs/blob/main/overview/understanding-ocsf.md) · [编译格式](https://github.com/ocsf/ocsf-schema-compiler/blob/main/docs/format.md)

当前目录包括 14 个类（含基础事件）。生成器检查上游无 profile 条件的必需根字段是否有缺漏，运行校验还检查选中的类型、枚举和对象约束。这个范围覆盖现有日志，也留有分析所需的标准位置。语义完整性还取决于采集源能否提供、规则是否保留以及查询是否实际使用。

| 类 | 现有数据能支持什么 | 优先验证或补样 |
| --- | --- | --- |
| 0 基础事件 | 保留时间、来源、活动和通用状态，支持未知分类排查 | 单列未知分类率，避免进入任何特定事件告警条件 |
| 1001 文件系统活动 | `file.path`、`file.hashes`、设备和操作者可定位文件 | 增加原生终端语料，核对对象值和可比较的哈希算法 |
| 1007 进程活动 | PID、进程 UID、父进程 UID、命令行和设备支持进程链 | 真实样例核对进程 UID 的稳定性，PID 需结合设备和时间 |
| 2002 漏洞发现 | `finding_info.uid`、`vulnerabilities`、`resources` 可关联资产和漏洞 | 核对漏洞标识、受影响资源及修复状态在不同扫描周期是否可对账 |
| 2004 检测发现 | `finding_info.title`、分析器名称或 UID、置信度、资源支持判定 | 核对来源发现 ID、分析器 UID、影响对象及置信度，区分来源发现与平台生成告警 |
| 3001 账号变更 | 操作者、目标账号、状态与来源端点可审计 | 验证来源有 actor 时保留，覆盖同名账号不同 ID 与失败操作 |
| 3002 认证活动 | 用户、目标端点或服务、源 IP、协议和会话可用于登录分析 | 天眼 NDS 样例以实际字段为准。补成功、失败、账户不明及无会话或 MFA 的样例 |
| 3007 用户管理 | `actor.user`、`user`、`updated_user` 和权限用于变更溯源 | 区分操作者、受影响账号和变更后的账号值，验证授权和撤权 |
| 4001 网络活动 | 双端点、端口、协议、连接 UID 和 TLS SNI 支持会话聚合 | 测试同一会话多个报文、NAT 或中间节点可用时的标准字段，以及流向和字节单位 |
| 4002 HTTP 活动 | 方法及活动码、URL 主机与路径、响应码、双端点支持 Web 调查 | 保留主机与路径的独立语义，区分客户端身份和事件来源，核对对敏感 URL/头部的采集范围 |
| 4003 DNS 活动 | `query`、`answers`、操作码和响应码支持域名关联和失败趋势 | 验证查询与响应、多答案、NXDOMAIN 以及端点方向，保持查询类型与活动类型独立 |
| 4004 DHCP 活动 | 双端点与活动区分请求阶段 | 补地址分配和租约样例，校验客户端标识与分配地址的标准路径 |
| 4008 FTP 活动 | 命令和端点支持控制连接审计 | 补成功、拒绝、会话及文件的厂商证据，再决定可用标准字段 |
| 6003 API 活动 | 调用方、目标服务、云账户、区域与资源支持跨账号追踪 | 补不同身份、授权结果和资源标识的真实事件 |

两套内置脚本目前用接收时间和未知严重度作为统一基线。发生时间与接收时间分开存储，但这两份脚本尚未保留来源时间语义。有可靠上游时间、事件 ID、活动或严重度时，应优先保留到对应 OCSF 字段，并用实际语料校验时区、单位和单位换算。没有证据的字段继续缺省或保持标准的 Unknown 表达。

一次报文可产出多个事件。`metadata.uid` 去重单个事件，`metadata.spx.source_record_id` 将同一报文产出的候选关联，`output_index` 保持原始位置。`metadata.original_event_uid` 属于上游的源事件 ID。复审发现原目录漏了线上实际写出的 `source_record_id`、`source_revision`、`output_index`，仍列有旧分支及已退役字段。本轮用 Kafka 重放用例复现并修复。独立校验器从同一份[扩展定义](../../../src/apps/ingest/schema/events/event-contract.json)读取平台字段，其余字段依照上游。

需要按类制定带证据的覆盖指标。每个分析场景选两份可关联和一份不可关联的真实输入，验证告警条件、聚合键、合并后的多来源及去重窗口。先覆盖认证、DNS、HTTP、连接、检测发现，再根据真实数据扩展。OCSF observables 可用于抽取跨类可观察量，按查询收益验证后再决定持久化。[OCSF observables](https://github.com/ocsf/ocsf-docs/blob/main/articles/defining-and-using-observables.md)

## 数据库审查

| 对象和索引 | 查询行为及后续验证 |
| --- | --- |
| `ingest.parsing_rules` | UUID 主键及小写规范化名称唯一索引适合管理页排序。名称、厂商、产品的 `strpos` 是包含匹配，B-tree 只帮助排序。总数查询、零命中和深页仍须扫描。在规则量或延迟达到瓶颈后比较 trigram 策略、分页和计数，不提前增加存储开销。[PG trigram](https://www.postgresql.org/docs/16/pgtrgm.html) |
| `ingest.inputs` | 单规则 FK、启用时必绑的 CHECK、按规则统计和删除校验所需部分索引已具备。协议 JSONB 列承载协议专用字段，Kafka 凭据是引用、HTTP 凭据是摘要。热路径按 ID 读取。下一步用真实接入规模核对端口发现、后台扫描和空绑定操作。 |
| `kafka_partition_heads` 和 `kafka_execution_boundaries` | 按接入和分区锁定准备水位。快照主键多列支持向后找最近生效位点。单条消息准备一次事务，分区越热锁预算越紧。快照按变更频率乘分区数增长，且保存脚本。保留期必须同时考虑源位点、重置和可重放的窗口。评估按分区批量准备并在确认后推进，先通过旧位点重放和变更交叉的测试。 [PG 多列索引](https://www.postgresql.org/docs/16/indexes-multicolumn.html) |
| `ingest.audit_outbox` | 待投递部分索引按入队时间及 ID 读取。确认后删除，永久拒绝记录保留但不进入待投递索引。需要监测积压年龄和拒绝增长，并明确归档或清理策略。审计 ID 由 IAM 去重。 |
| ClickHouse `events` | 月分区，排序键为 `(class_uid, event_time, event_id)`。按类和时间检索具备排序前缀。按事件 ID 和时间回查不提供类前缀，`FINAL` 保证合并前去重，扫描范围应测量。先用 `EXPLAIN indexes = 1` 和实际 read_rows、峰值内存对比按类查询与单事件回查，再评估额外 projection 或跳数索引的存储和写放大。[CK 稀疏主索引](https://clickhouse.com/docs/concepts/core-concepts/primary-indexes) |

PG 16.15 的隔离库插入 20,000 条规则和 10,000 条 Kafka 执行边界。真实规则查询首屏的单次执行约 0.63 ms，使用名称唯一索引辅助排序，之后按包含条件过滤。快照查找使用复合主键反向扫描，单次执行约 0.11 ms。以上是暖读的执行计划样本，未测并发锁竞争、零命中和深页，不能用来推导生产吞吐。

ClickHouse 用实际 Event 表 DDL 建立隔离表，写入同一月 262,144 条合成记录，分布于 16 个类。在相同时间窗和 `FINAL` 下，按事件 ID 回查命中 31/32 个数据粒度，按类和时间筛选命中 2/32。这里记录的是执行计划的粒度数，后续仍需用真实写入分布测量 `read_rows`、查询 P99 和索引写入开销。

## 性能验证

发布模式微基准使用 Apple M1 Pro，脚本编译按各 30 次均值统计。样例预热后分别执行 10,000 次，包含 VRL 执行、OCSF 归一化和 JSON 序列化。

| 工作 | 测得 |
| --- | --- |
| 编译天眼 JSON / NDS Syslog 规则 | 54.3 ms / 64.0 ms 均值 |
| Kafka HTTP 样例，214 B | P50 23.58 µs · P99 32.92 µs |
| Kafka DNS 样例，224 B | P50 19.50 µs · P99 27.63 µs |
| Syslog 认证样例，294 B | P50 28.96 µs · P99 53.83 µs |

`cargo bench --locked -p spx-ingest --bench sample-processing` 可复现。短样例、单线程微基准无需外部组件。同一机器的 macOS ARM64 release 二进制为 27.1 MiB，未额外裁剪，仅作为本机基线。网络、数据库、分区协调、归档、长稳及 Rust 对 Go 的等价工况差值需要分别测量。语言选型使用相同测试环境、负载、功能及镜像内容对照。

大规模验证分三组。第一组在目标 Linux 比较冷编译、热点及大量规则版本，测量 CPU、RSS、预算和 P99。第二组用受控依赖进行协议混合、单报文多事件、超限、Kafka/ClickHouse 背压和重启，按输入、确认、诊断、重放、归档逐级对账。第三组用代表日写入量验证 ClickHouse 热窗、跨月、事件回查和资产聚合。60 分钟稳态、8 小时长稳在专用容量环境按 [容量规范](../event-contract/performance.md)执行。吞吐指标使用每秒输入、输出、归档事件数以及 MiB/s。

本轮通过 20 项 Cargo 常规测试、5 项真实组件测试、19 项 Ingest 浏览器端到端用例，独立校验器按固定 OCSF 编译产物验证 28 条标准事件。SQLx 元数据、目录漂移、Clippy 与 rustdoc 校验同时通过。CI 已配置内置规则及 PostgreSQL 安装复核，本轮执行的是对应的本地门禁。
