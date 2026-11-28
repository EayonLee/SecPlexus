# 日志检索与 Agent 自主溯源调研

调研日期 2026-11-28。依据厂商公开文档和开源项目源码核对产品行为。部署档位、许可和地区会影响功能可用性。各厂商披露的调查时延、检索额度和吞吐量采用各自环境与负载，适合了解产品边界，SecPlexus 容量以本项目实测为准。

**建议下一步交付日志检索和可供 Agent 复用的取证能力。** Ingest 继续从 ClickHouse 提供标准事件查询。告警模块上线后通过事件引用取证，再用同一套查询能力支持告警驱动的自动调查。日志检索和告警处置各自保有合适的读写边界。

## 国外产品怎么做

| 产品 | 人工检索与调查 | Agent 能力及其边界 |
| --- | --- | --- |
| Splunk Enterprise Security | SPL 搜索。Mission Control 把检测发现、调查、证据和时间线放在运营工作区，分析师可认领、调整状态并给出结论。[Mission Control](https://help.splunk.com/en/splunk-enterprise-security-8/user-guide/8.6/mission-control/overview-of-mission-control-in-splunk-enterprise-security) | ES 8.8 文档说明 Triage Agent 能自动取证，在发现详情中展示建议结论、工具、证据和调查覆盖率。分析师的处置结论独立保存。Autonomous Response 标注为受控发布。[分诊与调查](https://help.splunk.com/en/splunk-enterprise-security-8/administer/8.8/agentic-capabilities-in-splunk-enterprise-security/setting-up-the-triage-and-response-agents-in-splunk-enterprise-security) · [功能和许可](https://help.splunk.com/en/splunk-enterprise-security-8/administer/8.8/agentic-capabilities-in-splunk-enterprise-security/agentic-ai-offerings-in-splunk-enterprise-security) |
| Microsoft Defender XDR / Sentinel | Advanced Hunting 以 Kusto KQL 搜索事件、告警证据和实体。Microsoft Graph 有可编程入口，查询可以同时指定时间窗。[Graph 查询接口](https://learn.microsoft.com/en-us/graph/api/security-security-runhuntingquery?view=graph-rest-1.0) | Microsoft 单独交付钓鱼邮件分诊 Agent，并在搜寻产品中明确限制执行时间、结果大小和资源额度。平台限制可作为查询执行设计的参照。[钓鱼邮件分诊](https://learn.microsoft.com/en-us/defender-xdr/phishing-triage-agent) · [搜寻配额](https://learn.microsoft.com/en-us/defender-xdr/advanced-hunting-overview#quotas-and-usage-parameters) |
| Google SecOps | 查询基于 UDM 标准字段，支持 YARA-L 2.0 搜索、分组与统计。详情可查看标准字段和原始日志。大查询通过异步操作 ID 跟踪，完成后按页令牌取结果。[SIEM Search](https://docs.cloud.google.com/chronicle/docs/investigation/udm-search) · [异步搜索](https://docs.cloud.google.com/chronicle/docs/investigation/search-lro-api) | Gemini TIN 支持按部分日志类型和告警条件自动触发，也可手动触发。Agent 查实体历史和网络上下文，按结果决定下一步，在时间线展示调查过程并接受反馈。[TIN 调查](https://docs.cloud.google.com/chronicle/docs/secops/triage-investigation-agent?hl=en) |
| Elastic Security | Discover 支持搜索、字段筛选和 ES\|QL；告警在 Elasticsearch 内使用独立索引。Elasticsearch 的搜索 API 用 `search_after` 加 PIT 保持深翻页时的结果视图。[Discover](https://www.elastic.co/docs/solutions/security/investigate/discover-security) · [深分页](https://www.elastic.co/docs/reference/elasticsearch/rest-apis/paginate-search-results) | Attack Discovery 按相关告警组织潜在攻击叙事。Agent Builder 支持带类型参数的 ES\|QL 模板，工具按调用身份执行底层数据权限检查。[Attack Discovery](https://www.elastic.co/docs/solutions/security/ai/attack-discovery) · [查询工具](https://www.elastic.co/docs/explore-analyze/ai-features/agent-builder/tools/esql-tools) · [权限检查](https://www.elastic.co/docs/explore-analyze/ai-features/agent-builder/permissions) |
| CrowdStrike Falcon Next-Gen SIEM / LogScale | Advanced Event Search 使用 CQL，查询按过滤、变换和聚合逐段执行。CQL 是 CrowdStrike Query Language。[CQL 语言参考](https://library.humio.com/crowdstrike-query-language/cql.html) | Charlotte AI Detection Triage 是面向检测的独立分诊能力。公开资料说明了产品操作和能力范围，内部查询架构未公开。[Detection Triage](https://www.crowdstrike.com/en-us/resources/tech-hub/charlotte-ai/detection-triage-with-charlotte-ai/) |
| Dropzone AI | 调查由已接入的告警触发，再通过集成取日志、实体和上下文。复核页可打开查询、数据源和支持证据。[调查流程](https://docs.dropzone.ai/dropzone-101/terms-and-defs/investigations) | 结论包含证据不足的状态。分析师可改判、留理由、重新调查，并将经确认的经验用于后续调查。厂商描述的是可操作流程，效果仍取决于接入数据。[人工复核](https://docs.dropzone.ai/best-practices/deep-dive-into-investigation-reviews) |
| nano SIEM | 与 SecPlexus 最接近的存储分工。ClickHouse 保存 OCSF 日志和检测发现，PostgreSQL 保存运营告警和案件，日志查询语言 nPL 编译到 ClickHouse SQL。[存储与查询](https://nano.rs/docs/concepts/deployment-models/#storage-and-query) | 调查使用日志查询能力。交互检索和长时间搜寻有优先级、运行槽位、排队和资源预算。[PIVT](https://nano.rs/docs/agents/pivt/) · [检索配置](https://nano.rs/docs/settings/search/) |

SPL、Kusto KQL、YARA-L、ES|QL、CQL 和 nPL 各有对应的引擎和字段模型。AWS Security Lake 也提供直接用 SQL 查询 OCSF 字段的示例。查询语言选型可以围绕现有引擎和用户任务独立评估。[AWS Security Lake 查询示例](https://docs.aws.amazon.com/security-lake/latest/userguide/subscriber-query-examples2.html)

AiSOC 源码提供了与我们接近的工具实现。认证查询接收账号、时间范围和条数等参数，由服务生成 ClickHouse 查询。公共查询入口分别返回失败、命中数和截断状态。Google TIN 也给自动调查规定了适用数据和运行额度，达到上限后会有告警未被自动调查。运营界面需要能看出哪些告警做过调查、查了哪些来源、哪些仍需人工补查。[AiSOC 工具源码](https://github.com/beenuar/AiSOC/blob/b079731462d968fa8b3ebe5e9dedaac51c4156d2/services/api/app/services/investigation_tools.py#L154-L195) · [Google TIN 触发条件](https://docs.cloud.google.com/chronicle/docs/secops/triage-investigation-agent?hl=en#trigger_tin)

## 对 SecPlexus 的设计建议

目前 Ingest 能按事件 ID 和时间范围回查 ClickHouse。标准字段、类型和枚举已有 OCSF 目录，ClickHouse 维护其中一批常用字段的物理投影。下一步把已有字段真源接到检索，优先核查账号、主机、源 IP 和目的 IP 在各事件类中的实际路径、覆盖情况和可查询投影。告警的状态、负责人和证据关系按后续告警规格归 PostgreSQL。[事件存储](../../plans/event-contract/storage.md) · [Event 与 Alert](../../plans/event-contract/spec.md#核心实体与代码边界)

| 设计项 | 建议 |
| --- | --- |
| 页面 | 用现有列表和详情组件。主路径为时间范围、来源和事件类型筛选，按标准字段加条件，点击一行查看标准字段、解析状态和原始日志。提供账号、主机或 IP 的继续检索入口，保留当前时间窗。页面采用既有双语字段目录和显示时区。 |
| 查询语言 | 基础页面用筛选器生成结构化条件。高级文本查询选型优先核验只读 ClickHouse SQL，字段和函数能力以日志数据集公开的定义为准。Ingest 对参数、字段和查询预算统一校验。跨 PG 和 CK 的通用 SQL 适用于已明确的跨库统计需求，告警取证按事件引用批量回查即可。 |
| 可复用查询接口 | 围绕三个调查动作设计和实测接口。查某账号或 IP 在时间窗内的活动摘要，继续查看按时间排列的记录，按证据引用批量取详情。页面与 Agent 工具调用同一查询逻辑，Agent 输入时间窗、实体、字段和游标等有类型的参数。 |
| 翻页和大查询 | 用稳定排序键和游标续页，锁定请求的时间范围和条件。定义迟到日志和持续写入时的可见性。列表与时间线读取必要列，详情按需取正文。交互查询有超时和扫描预算。需要查长窗口并完整分页的批量任务，可在有实际负载后评估异步结果集、取消和结果有效期。 |
| 证据和结论 | 调查结果记录实际使用的查询范围、数据来源、证据 ID、命中与限制状态。明确区分查无记录、数据源缺失、读取失败、超时和结果截断。运营人员从结论跳到相应证据，可复跑查询，并保留人工结论及理由。 |
| 权限和运行预算 | Ingest 按调用身份校验查询权限，让调查任务使用范围明确的只读取证能力。按任务和服务限制并发，检测和交互查询保留资源，重查遵循相同权限。模型调用经现有架构约定的模型网关。处置交由后续 SOAR 和授权流程。 |

这些选择分别参考 Google 的标准字段检索、Elastic 的类型化查询工具和深分页、nano 的查询限制、Dropzone 的证据复核。[Google Search](https://docs.cloud.google.com/chronicle/docs/investigation/udm-search) · [Elastic 工具](https://www.elastic.co/docs/explore-analyze/ai-features/agent-builder/tools/esql-tools) · [nano 查询预算](https://nano.rs/docs/settings/search/) · [Dropzone 复核](https://docs.dropzone.ai/best-practices/deep-dive-into-investigation-reviews)

现有技术架构记录了 `过滤条件 | SQL` 的构想。日志检索立项时应以真实调查任务验证这项构想和只读 ClickHouse SQL，最终确定一个高级文本入口。Agent 取证接口可以独立于这项界面语法选型。[现有检索构想](02-technical-architecture.md#63-检索不自研发语言)

## 三段交付及验收

1. **日志检索。** 用现有接入链路写入认证、网络和进程样本，在页面按时间、类型和实体检索，打开原文与标准字段。真实 ClickHouse 验证跨类别 IP 搜索、连续翻页、迟到日志和批量回查。以每天 1,000 万条作为候选测试档，在持续写入下实测混合查询，记录首屏和续页 P95/P99、扫描字节、超时、队列等待和写入积压。根据实际查询计划决定索引或投影。[现有容量验收](../../plans/event-contract/performance.md)
2. **告警运营。** 用同一组样本生成一条需要处置的真实告警。页面可看触发原因以及关联日志，按证据引用批量读取。验收重试、并发更新、权限和查询故障时的界面提示。
3. **自主溯源。** 选账号异常登录做第一条端到端调查。告警触发调查任务，Agent 查账号认证情况、同源 IP 涉及的其他账号及关联主机活动。输出结论、证据链和无法验证的部分，供分析师复核。验收用例同时覆盖证据足够、数据不足、无权访问、查询超时和重复触发，记录结论与证据一致性、缺口识别率、调用次数和人工复核耗时。先观察调查质量，再决定自动化授权。
