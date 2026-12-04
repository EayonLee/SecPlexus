# Ingest 解析器模型调研

## 上游证据

| 参考 | 核对结果 |
| --- | --- |
| Vector 0.50.0 | 分帧使用 `method`，帧内解码使用 `codec`。解码配置是 Serde 内部标记的 Rust 枚举，JSON 和 VRL 各有自己的配置。构建时按枚举变体创建解码器，VRL 在此时编译。Vector 的 Remap 另支持在变换脚本中组合 JSON、正则和 CSV 等解析函数。[分帧](https://github.com/vectordotdev/vector/blob/v0.50.0/lib/codecs/src/decoding/mod.rs#L80-L97) · [解码配置](https://github.com/vectordotdev/vector/blob/v0.50.0/lib/codecs/src/decoding/mod.rs#L226-L311) · [构建](https://github.com/vectordotdev/vector/blob/v0.50.0/lib/codecs/src/decoding/mod.rs#L366-L377) · [VRL 编译](https://github.com/vectordotdev/vector/blob/v0.50.0/lib/codecs/src/decoding/format/vrl.rs#L52-L73) · [VRL 函数](https://vector.dev/docs/reference/vrl/functions/#parse_json) |
| OpenTelemetry Collector Contrib 0.142.0 的 Stanza | 每个算子以明确的 `type` 选择配置，反序列化拒绝缺失或未知类型。JSON 可配置数字处理，正则提取命名捕获组，CSV 有字段名、分隔符及引号规则。注册机制服务于可串联和分支的算子序列。[配置代码](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.142.0/pkg/stanza/operator/config.go#L33-L55) · [算子序列](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.142.0/pkg/stanza/docs/types/operators.md) · [JSON](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.142.0/pkg/stanza/docs/operators/json_parser.md#L1-L17) · [正则](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.142.0/pkg/stanza/docs/operators/regex_parser.md#L1-L22) · [CSV](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.142.0/pkg/stanza/docs/operators/csv_parser.md#L1-L22) |
| Serde | 内部标记允许把类型字段和变体参数放进同一个对象。无标记枚举按顺序尝试变体，取第一个成功结果。JSON 等自描述格式默认忽略未知字段，可用 `deny_unknown_fields` 拒绝。[枚举表示](https://serde.rs/enum-representations.html#internally-tagged) · [容器属性](https://serde.rs/container-attrs.html#deny_unknown_fields) |
| PostgreSQL 16 | 官方建议 JSONB 文档采用可预测结构，每个文档对应一次独立更新的业务对象。更新持有整行行锁。JSON 键缺失时，提取运算符返回 SQL NULL，而 CHECK 接受 NULL。[JSON 类型](https://www.postgresql.org/docs/16/datatype-json.html#JSON-DOC-DESIGN) · [提取运算符](https://www.postgresql.org/docs/16/functions-json.html#FUNCTIONS-JSON-PROCESSING) · [约束](https://www.postgresql.org/docs/16/ddl-constraints.html#DDL-CONSTRAINTS-CHECK-CONSTRAINTS) |

## 对 SecPlexus 的推导

- **规则定义。** 建议在 `RuleDefinition.parser` 内用唯一的 `type` 判别字段，当前唯一变体为 `{"type":"vrl","source":"…"}`，在 Rust 用内部标记枚举接收。类型和参数一次验证、修改和快照。单变体直接由枚举匹配即可。接入协议负责接收和分帧，规则负责从单条报文生成有序候选，事件模块继续逐项校验 OCSF。Ingest 的 VRL 白名单已有 `parse_json`、`parse_regex` 和 `split`，通用 CSV 引号和字段规则有独立语义。将来有明确用例时，再选择在 VRL 中加函数或定义新变体，并给新变体规定映射和诊断。[本地 VRL 契约](../../../src/apps/ingest/src/parsing_rules/vrl.rs) · [接收与候选](../../../src/apps/ingest/src/inputs/receive.rs) · [OCSF 校验](../../../src/apps/ingest/src/events.rs)
- **持久化。** 建议规则行和 Kafka 位点快照各保存一份同形的 JSONB 定义。规则列表沿用现有元数据投影。数据库约束应检查对象、已知标签和源码是非空 JSON 字符串，用 `IS TRUE` 等方式使缺字段写入失败。脚本编译和预算由 Ingest 执行边界校验。未发布的开发版本直接以新结构初始化空库，在可重置的隔离开发资源上验证基线及内置规则安装。 [本地基线](../../../src/apps/ingest/migrations/pg/202612010001_baseline.sql) · [列表查询](../../../src/apps/ingest/sql/queries/parsing_rules/list_rules.sql)
- **重放。** 新基线运行后，Kafka 重试按分区位点读取当时冻结的规则定义、版本和执行契约，后续编辑从新位点生效。保留分区水位行锁和原子写入边界，快照随分区和实际配置变更增长。缓存依赖同一规则版本的定义不可变，执行契约变化时应核对缓存身份。 [位点快照](../../../src/apps/ingest/src/repository/kafka.rs) · [编译缓存](../../../src/apps/ingest/src/inputs/execution.rs)
- **事件身份。** RFC 9562 要求同一命名空间和同一规范化名称生成相同的名称型 UUID。建议新基线定义独立于解析类型及执行契约的版本化 UUIDv5 名称，按接入、主题 UUID、分区和位点定位原始报文，并区分报文级诊断和有序候选。用新基线内同一位点重放后的标识验证稳定性。 [Kafka 事件标识](../../../src/apps/ingest/src/inputs/kafka_record.rs) · [RFC 9562 §5.5](https://www.rfc-editor.org/rfc/rfc9562.html#section-5.5) · [RFC 9562 §6.5](https://www.rfc-editor.org/rfc/rfc9562.html#section-6.5)

本次核对上游文档和本地源码。空库初始化、真实 PostgreSQL 约束和新基线的 Kafka 重试仍需在实现验收中实测。

## 工作台与完整规则定义补充

登录后参考页的可见证据和界面取舍在[工作台对标](workbench.md)。解析前匹配、带类型标签的解析器配置和解析后映射组成同一个 `RuleDefinition`，把整份定义作为一次编辑与一次 Kafka 位点快照的单元。解析器枚举的选择依据仍来自 Vector。OpenTelemetry 的 router 显示内容筛选可位于解析前，其「首个路由命中」和无命中处理属于该项目的产品语义。SecPlexus 的单接入、单规则用一个匹配判定和独立的 skipped 状态。 [Vector codec](https://github.com/vectordotdev/vector/blob/v0.50.0/lib/codecs/src/decoding/mod.rs#L226-L311) · [Stanza router](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.142.0/pkg/stanza/docs/operators/router.md)

- **正则**采用 Rust `regex` 引擎支持的表达式。官方实现明确排除反向引用和前后瞻，并公开有限搜索复杂度。条件会在保存准备阶段预编译，模式大小、报文字节和配置项数量仍设上限。 [Rust regex 上游](https://github.com/rust-lang/regex/blob/fde4946d4a3cb367338a21493ec91ec7106a12b4/src/lib.rs)
- **源字段路径**采用 JSON Pointer，避免带点号的厂商键与嵌套层次歧义。标准字段路径沿用 OCSF 和目录选择。 [JSON Pointer](https://www.rfc-editor.org/rfc/rfc6901) · [OCSF 1.10.0 字典](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/dictionary.json)
- **事件类**由固定 OCSF 上游提供字段、枚举和继承规则，运营推荐补充放平台清单。上游 HTTP 活动包含按方法定义的活动枚举；它和参考界面中「HTTP类」的可见标签没有可证明的契约对应关系。 [OCSF 1.10.0 HTTP Activity](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/http_activity.json)

## 三个参考项目的实践

| 资料 | 可复核的观察 | 采用方式 |
| --- | --- | --- |
| 曜鉴编辑器与规则库 | 单页把样例、VRL、解析结果与映射放在一起。实际映射表区分源字段、标准字段和源字段值。十类字段组包括 HTTP、EMAIL、DLP、NETFLOW、EDR、WAF、HIDS，以及人工处置、SOC 数据权限和安全分析。 | 保留单页配置和并列对照，增加默认值列。输出类型选 OCSF 事件类，按业务分组帮助查找。源端格式与完整采集链路单独记录。 [规则逐条证据](yaojian-evidence.md) |
| 开源 AiSOC（beenuar，源码快照 `b0797314`） | 连接器读取厂商结构，一些连接器把输入对象存为 `raw_event`。通用转换把对象序列化成 OCSF `raw_data`，无法由此保证输入字节一致。分类目录按来源登记夹具和事件类型，新增未分类类型会触发检查。 | 借鉴统一规范字段和语料门禁。SecPlexus 入站按真实字节留存，试算和实时运行走同一实现。 [厂商连接器](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/services/connectors/app/connectors/aws_cloudtrail_s3.py#L560-L647) · [OCSF 转换](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/packages/ocsf/src/normalize.ts#L98-L155) · [语料门禁](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/schemas/event_catalog/README.md) |
| Wazuh 4.14.11 | 预解码、字段解码、规则检测可分阶段测试。归档及告警分别写入和索引，`full_log` 可作为原文。JSON 解码可按匹配位置剥掉前缀，支持嵌套对象。源码有把数组整体序列化的路径，无法以此证明对象数组成员已逐个成为结构化事件。 | 借鉴原文与告警分开的生命周期、按阶段可定位的样本测试。SecPlexus 的对象数组、多输出、重复键和无效成员由自己的契约和实收测试约束。 [Logtest 集成测试](https://github.com/wazuh/wazuh/blob/v4.14.11/tests/integration/test_logtest/test_rules_decoders_load/test_load_rules_decoders.py#L133-L190) · [JSON 解码源码](https://github.com/wazuh/wazuh/blob/v4.14.11/src/analysisd/decoders/plugins/json_decoder.c#L247-L434) · [归档与告警索引](https://documentation.wazuh.com/current/user-manual/wazuh-indexer/wazuh-indexer-indices.html) |

Vector 的 Remap 按配置编译、执行解析和生成多个事件，对失败与主动中断分别给出输出行为。SecPlexus 在运行前编译策略，保留候选下标和诊断。只有通过 `class_uid` 及字段校验的候选发布为标准事件。解析失败仍有来源记录可定位。 [Vector Remap 文档](https://vector.dev/docs/reference/configuration/transforms/remap/) · [执行源码](https://github.com/vectordotdev/vector/blob/v0.50.0/src/transforms/remap.rs#L567-L642)

## 从参考样例到设备支持

参考编辑页的样例可能已经过采集器封装。看到 `message` 字段只确认该阶段的输入形状。逐项核对接入协议和外层封装、VRL 能否提取、OCSF 能否准确表达、实收能否稳定写入。语料逐条说明样例可见性、匹配条件、结构特征、候选类别及待补证据。 [曜鉴样例矩阵](yaojian-evidence.md) · [SecPlexus 现有独立夹具](../../../src/apps/ingest/schema/parsing_rules/testdata)

| 输入变化 | 当前设计应处理的方式 | 需要独立实测的边界 |
| --- | --- | --- |
| 外层 JSON 里有纯文本、字符串化 JSON、Syslog 或键值报文 | 按实际协议分帧后保留完整原文，VRL 解析必要层级。内层可共用同一个 OCSF 类映射。 | 字符编码、转义、键值引号、重复键、未知前缀、空值以及每种设备真实日志的传输边界。 |
| 跨版本路径差异、缺字段或对象数组 | 在 VRL 中统一同类源字段。嵌套数组值保持原结构，候选数组显式拆成事件。 | 多候选按位置校验，其中一项坏记录仍有诊断。含点号的原字段、多值头和重复键需独立覆盖。 |
| 端点、网络、HTTP、邮件、DLP 等平台字段组 | 按源端真实动作、实体、网络及内容核对 OCSF 类和字段。未知类或证据不足可留存并诊断。 | 上游有适用类但本地目录还未纳入时须先增目录和夹具。设备名、分类名和语法解析成功均不足以确认字段映射正确。 |
| 设备只发摘要、正文超限、设备截断或一条日志有多个动作 | 有数据才提取标准字段。完整原文按来源记录去重，诊断与候选都能回查。 | 分清设备发送的原文、HTTP 实际正文、留存状态和归一化结果。由已提供的片段无法恢复缺失的数据。 |

### 23 条参考规则的覆盖判断

只读逐条打开 23 条规则，每条显示 1/1 个样例。4 条可见映射行，19 条打开时映射表为空。已有输出是编辑页面显示的预览。依此可判断处理形态和缺口，标准事件的字段语义及输入协议仍须按真实来源回放。以下编号对应[逐条记录](yaojian-evidence.md)。

| 规则序号 | 架构判断 | 交付前补证据 |
| --- | --- | --- |
| 1、3 | 外层 JSON 加字符串化 JSON 可以由一条 VRL 逐层解开。原文档保留外层。设备上报告警时，按实际检测事实选择标准类。 | 报文中数组的业务含义、设备版本、字段映射和检测证据。 |
| 2、9 | 外层 JSON 里的 Syslog 可由官方 VRL 处理，当前允许函数清单存在缺口。 | 各设备完整帧、时区或无时区情况、Syslog 头与业务正文界线、缺字段负例。 |
| 4、6、8、11 | JSON 中的键值文本可用现有 VRL 原语解开，字段仍须按各设备语义转换。WAF 流量和设备检测分别核对。 | 带引号、含等号、分隔符歧义、重复字段及实际地址、动作和结果语义。 |
| 5、7、10、12、13、14、16、18、19、20、21 | JSON 和经样例验证的正则形态可以覆盖提取。现有天眼夹具只证明自己的版本和数据形状。 | 厂商版本差异、字段路径、枚举及时间单位。各设备固定独立的标准事件预期。 |
| 15、17 | 官方 VRL 提供 CSV 解析，当前未开放。接入协议的一帧仍须对齐实际 CSV 记录。 | 列顺序和版本、引号内分隔和换行、尾部空列、缺列／多列、非法引号。 |
| 22 | 样例可见 JSON 外壳及内层 Syslog／字符串化内容。设计允许在同一脚本继续解包。 | 完整输入及已保存脚本的实际解析链。现有观察只确认 JSON 函数出现在可见片段。 |
| 23 | 页面注释描述风险详情带 HTTP 样本、或聚合告警带事件日志数组。设计可保留一份原文并输出多个候选，映射取实际候选字段。 | 两种形态都要实收验证。明确 HTTP 样本是证据还是独立活动，数组成员是相关证据还是独立事件。验证缺失正文、部分无效和排序。不得用一条可见样例宣布两种均已支持。 |

结论是单规则、VRL、OCSF 映射和独立原文的设计可以承接观察到的输入形态。当前实现还需要补齐函数、适用标准类、独立原文和设备语料。真实支持声明须到具体设备、协议、版本与日志类型。

### 当前代码的确认结果

- 曜鉴样例脚本实际可见 `parse_syslog` 和 `parse_csv`。当前 Rust Ingest 允许 `parse_json`、`parse_key_value`、`parse_regex` 等，另两项尚未开放。本地分别试编译两个函数，都得到 VRL 105 未定义函数诊断。实施复用官方 VRL 函数并增加带引号 CSV、转义、字段列数、不同 Syslog 头等场景。VRL `parse_csv` 只处理一个 CSV 记录，含引号的跨行记录需先验证传输分帧是否完整。现有 NDS 语料使用专用 Syslog 脚本，分别验收。 [本地函数清单](../../../src/apps/ingest/src/parsing_rules/vrl.rs) · [VRL CSV](https://vector.dev/docs/reference/vrl/functions/#parse_csv) · [VRL Syslog](https://vector.dev/docs/reference/vrl/functions/#parse_syslog)
- 当前目录有 14 类，支持 HTTP、DNS、网络、认证、进程、文件、检测发现等。邮件确有上游 Email Activity，本地目录尚未启用。取得真实邮件样本后，按发送、接收、扫描及实际来源映射，首批验证方向、发件人、收件人和消息标识。DLP、WAF、EDR 是设备领域标识。文件访问、网络活动和实际检测事实各自按证据选类。来源上报「疑似」时应与平台确认的处置结果分开。 [本地目录](../../../src/apps/ingest/schema/events/event-contract.json) · [OCSF Email Activity](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/email_activity.json)
- 本地现行实现运行 `check_rule`、`parsing`、`skyeye_rule` 三个 Cargo 测试目标，8 项通过。`skyeye_rule` 比对 13 条天眼 Kafka JSON 和 15 条 NDS Syslog 夹具的预期结果。这些覆盖现有规则及独立夹具，其他来源需新样本、新映射及真实协议回放。 [语料测试](../../../src/apps/ingest/tests/skyeye_rule.rs)

## 下游能力与字段归属

| 下游任务 | Ingest 先交付 | 消费方拥有 |
| --- | --- | --- |
| 日志检索、排障与取证 | 可查的事件时间、来源、类型、解析状态、标准值、原文关联；详情按需读原文。 | 查询、显示、聚合接口与分析权限。原文权限由 Ingest 服务端执行，审计由平台审计链路记录。 |
| 检测、告警和溯源 | 客观的活动、动作、结果、账号、设备、网络端点、进程实体、来源原生 ID、规则版本以及适用的标准告警证据。 | 检测条件、聚合键、窗口、去重、降噪、风险分类、平台生成的告警与证据链。设备自报的告警在符合契约时以对应事件类记录。 |
| 研判、工单和自动处置 | 稳定的事件及来源 ID，用于引用可授权读取的证据。 | 研判结论、责任人、案件状态、剧本、审批、动作和结果。AI 默认使用有权限的最小结构化证据。 |
| 数据访问与治理 | 经认证的数据接入身份和稳定来源关联。 | 接入访问范围、脱敏策略、审计、保留期限及读写权限。厂商日志的同名字段只按其原意提取。 |

曜鉴把数据接入、运营、智能体与平台管理放在独立导航。日志高级检索有源／目的 IP、收发件人等字段。数据接入导航提供聚合规则配置，运营的事件列表可以按聚合规则筛选。聚合详情描述过滤、合并和多项匹配时的优先级。单做解析只提供这些规则所需的标准字段和证据关联。聚合的优先级归下游聚合规则。角色和配置权限也有独立入口。界面没有验证具体执行和数据链路。 [曜鉴功能观察](yaojian-evidence.md#产品能力的只读观察) · [平台导航](yaojian-evidence.md#平台导航补查)

开源 AiSOC 的告警详情将已有告警 ID 交给调查入口，案件页维护时间线和处置，连接器规范化与这些 UI 分开。其检测模块有自己的 Sigma 到 OCSF 映射。Wazuh 的解码结果进入独立的规则检测阶段。SecPlexus 借鉴这一分工，结合 OCSF 1.10.0 定义处理设备事件和 Finding。 [AiSOC 告警详情](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/apps/web/src/components/alerts/AlertDetailView.tsx#L389-L416) · [AiSOC 案件页面](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/apps/web/src/components/cases/CaseWorkspace.tsx) · [AiSOC 检测映射](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/services/api/app/services/detections/ocsf_mapping.py) · [Wazuh 解码与规则测试](https://documentation.wazuh.com/current/user-manual/ruleset/testing.html) · [OCSF Detection Finding](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/findings/detection_finding.json)

## 参考规则的字段来源

曜鉴代表规则的可见脚本证明了三种输出行为：读取样例解析后的字段，脚本派生时间等值，以及写入固定常量。WAF 规则的映射表为空，脚本仍直接填入产品、厂商、来源和分类等内容。另有规则把输入的 `message` 赋给参考产品内部的 `raw_event`，只能说明该脚本保留了内层消息。现有只读证据无法证明规则页名称自动注入结果，也未执行这些脚本。SecPlexus 将脚本输出、可视化固定字段、映射缺失兜底和平台元信息分别定义在同一执行链中。 [曜鉴代表规则复核](yaojian-evidence.md)

## OCSF 1.10.0 的来源、转换溯源和邮件字段

- **原文。** `raw_data` 是归一化前收到的原文字符串，`raw_data_hash` 和 `raw_data_size` 对应同一份内容，大小以字节计。这三项均可选。可无损表示的授权导出适用 `raw_data`，常规查询使用规范字段。原始记录独立留存时，用平台来源记录 ID 关联。源系统分配的原生记录 ID 才填 `metadata.original_event_uid`。 [OCSF 原文字典](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/dictionary.json#L6311-L6325) · [基类](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/base_event.json#L97-L108) · [原生记录 ID](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/metadata.json#L82-L90)
- **产品与接入来源。** `metadata.product` 描述上报事件的产品，规则与事件界面用「厂商」和「产品」，归属解释使用标准的上报产品语义。对象必填，继承的约束要求 `name` 或 `uid` 至少一项，`vendor_name` 和产品 `version` 是推荐字段。接入配置中的厂商和产品可在它们确实代表上报产品时供平台填充。`metadata.log_provider` 是实际记录日志的服务，`log_name` 是日志名称，例如目的存储桶或 SIEM 索引，`log_source` 是来源日志系统或组件。各跳日志产品可放入 `metadata.loggers[].product`，Finding 关联事件的产品放入该条 `related_event.product`。数据接入名称和 ID 用自己的平台字段。 [产品字典](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/dictionary.json#L5908-L5912) · [产品对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/product.json#L22-L42) · [继承约束](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/_entity.json#L7-L24) · [日志元数据](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/metadata.json#L53-L95) · [日志产品](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/logger.json#L33-L55) · [关联事件产品](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/related_event.json#L45-L51)
- **解析规则溯源。** OCSF 的可选 `metadata.transformation_info_list[]` 能描述实际转换，条目推荐填 `name`、`uid`、`time`、`url_string`，也可填 `lang` 和实施转换的 `product`。需要标准化导出时，可使用执行时的规则名称及 ID、转换时间与真实规则链接。规则版本、执行契约和解析结果仍由平台语义记录。采用转换记录的 `uid` 作为规则 ID 的权威路径。平台扩展保留 `metadata.spx.parsing_rule_version`，使同一规则不同版本可追溯。Finding 的 `analytic` 则描述产生发现的分析及版本。 [转换列表](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/metadata.json#L125-L127) · [转换条目](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/transformation_info.json#L1-L32) · [Analytic](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/analytic.json#L119-L125) · [Ingest 字段目录](../../../src/apps/ingest/schema/events/event-contract.json)
- **邮件活动。** 采用 Email Activity（4009）。Email File Activity（4011）及 Email URL Activity（4012）自 1.3.0 弃用，官方分别指定 `email.files[]` 和 `email.urls[]`。4009 要求 `activity_id`、`direction_id`、`email`，且 `email` 内至少有邮件头 `from` 或 `to` 之一。事件顶层的 `from`、`to` 表示信封；`email.subject`、`email.message_uid` 是推荐字段。`email.message_uid` 是邮件头 Message-ID，`email.uid` 是邮件线程 ID，`message_trace_uid` 是传输跟踪 ID。每个附件需 `name`、`type_id`，路径、扩展名和摘要是推荐项；每个 URL 至少有 `url_string` 或 `path`。目录与校验需在对象及数组成员上保留这些约束。 [Email Activity](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/email_activity.json) · [弃用的附件类](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/email_file_activity.json#L1-L14) · [弃用的 URL 类](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/email_url_activity.json#L1-L14) · [Email 对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/email.json) · [邮件标识字典](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/dictionary.json#L4973-L4995) · [File 对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/file.json) · [URL 约束](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/url.json#L43-L53)
- **上游实现对照。** AiSOC 的通用转换分别设置来源连接器 ID、报告产品和事件 ID，`raw_data` 由结构化载荷重序列化。其转发告警邮件映射为 Finding，分类应依据内容表达的事实。Wazuh 的事件可同时有 `decoder.name` 和检测 `rule.id`。ECS 用 `event.original` 保留原文，默认仅从 `_source` 取回，`observer` 对应观察或上报活动的设备或产品，Elasticsearch 的当前管道名由 `_ingest.pipeline` 提供。Vector 把采集器元数据与事件数据分开，失败路径可携带组件 ID。四者都给出了可沿用的区分，平台接入、解析器身份、上报产品、检测规则各自保有其来源。 [AiSOC 转换](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/services/ingest/internal/normalizer/normalizer.go#L890-L909) · [AiSOC 邮件模板](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/services/ingest/internal/normalizer/templates/email-forwarded.yaml#L20-L36) · [Wazuh JSON 输出](https://github.com/wazuh/wazuh/blob/v4.14.11/src/analysisd/format/to_json.c) · [ECS 原文](https://www.elastic.co/docs/reference/ecs/ecs-event) · [ECS 观察者](https://www.elastic.co/docs/reference/ecs/ecs-observer) · [Elasticsearch 管道](https://www.elastic.co/docs/reference/ingest-processor/pipeline-processor) · [Vector 元数据](https://vector.dev/blog/log-namespacing/) · [Vector 失败路径](https://github.com/vectordotdev/vector/blob/v0.50.0/src/transforms/remap.rs#L495-L509)
