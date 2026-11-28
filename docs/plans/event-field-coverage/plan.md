# 事件字段覆盖实施计划

状态：已实现，术语的运营人员复核待完成。交付范围与逐类判断见[需求与审查结论](spec.md)。沿用现有[向导](../ingest-rule-field-workflow/spec.md)、[验证流程](../ingest-rule-validation/spec.md)和[事件存储契约](../event-contract/storage.md)。

## 一、校正标准约束

1. 在构建时从锁定的 OCSF 编译产物读取已支持类及对象的必填属性、条件、互斥关系、数组层级、Profile 和弃用状态。上游拥有英文名、类型、枚举、约束。Ingest 的人工契约只维护发布范围、中文词条、平台取值策略、确有依据的额外约束和推荐顺序。沿用 `generate.py → catalog.json`；生成时发现与上游冲突或无法成立的必填组，给出类号和路径并失败。[生成器](../../../src/apps/ingest/schema/events/generate.py)
2. 编译条件时沿已发布路径走完整对象链。生成可选对象的字段才激活该对象的要求；每个数组元素独立校验。互斥、至少一项、只能填写指定枚举及该类实际声明的伴随字段，均在对应作用域生效。一个类可能允许很多种身份，目录可以只开放有来源、有验收样本的路径；每个必填组至少提供可用的合法路径，界面和文档明确平台支持的子集。已发布的 Cloud、Security Control 等 Profile 字段要核实它们的适用条件和 Profile 标识，避免把可选 Profile 的约束施加给全部事件。
3. 优先修正三组已知差异。操作者开放进程和服务应用身份，设备开放 IP，用户开放账号对象中的名称和 UID。漏洞逐项支持 CVE、CWE、厂商公告三种表达；三者只能选一种，并验证该对象的 UID。HTTP 接受请求侧或响应侧；只有请求方法时允许以 `http_request.http_method` 形成请求对象。若同一来源方法还用于计算顶层 `activity_id`，复用该映射按本类枚举转换，允许自定义方法保留原文，禁止从未知或响应码虚构请求。
4. 将 3001 从新规则的选择与推荐中退下，账号管理接入使用 3007。核对类型选择、复制、样本、文档和目录接口；用各自类号解读已有测试数据。按开发阶段约定清理失效示例，不增设旧类写入接口或自动改码。[3001](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/iam/account_change.json) · [3007](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/iam/user_management.json)

## 二、发布调查用得上的字段

推荐行仍由现有 `recommended_mapping_paths` 维护，每个字段写清楚能回答哪个问题。下表是相对当前目录的具体交付；“默认”采用需求表的逐类顺序，“供添加”使用同一选择器。已有的字段只调整推荐位置。多值对象沿用结构化输入并校验成员，保留数组中的对应关系；不要求操作者学习数组下标语法。

| 范围 | 已有基础 | 要补的标准路径或调整 |
|---|---|---|
| 公共 | 平台事件 ID、时间及来源、来源产品、消息、状态 | 供添加 `metadata.original_event_uid`。只映射来源确实提供的记录标识；例如 Windows 事件代码 4624 反复出现，不能作为单条记录 ID。来源需要按事件代码筛选时，用 `metadata.event_code`。两项都允许缺失。 |
| 文件、进程 | 文件名与路径、进程 PID/UID/命令行、父 PID | 补 `actor.process.uid`、`actor.process.pid`、`device.ip`；进程默认候选增加 `process.parent_process.uid`。文件哈希分别用 `file.hashes[]` 或 `process.file.hashes[]`，每项保留 `algorithm_id`、`value`。把映像路径附在进程上时，也验证已生成文件对象的名称和类型。 |
| 漏洞、检测 | 发现 ID、标题、状态、置信度；漏洞类现已接收 CVE | 优先开放 `resources[]`，资源名或 UID 至少一个。漏洞侧补 `vulnerabilities[].advisory.uid`、`vulnerabilities[].cwe.uid`、`vulnerabilities[].affected_packages[]`，每个包保留名称和版本。检测侧开放 `finding_info.analytic` 时同时支持规则类型 `type_id` 和 `name / uid` 至少一项。 |
| 认证、用户管理 | 目标用户、来源 IP、登录类型、服务、操作者账号 | 开放 `user.account.name / uid`、`service.uid`（认证）、`session.uid`（认证）、`privileges[]` 与 `updated_user.name / uid`（用户管理）。保留已有 `is_mfa`、`auth_protocol_id` 供添加。单条日志缺少目标和发起方中的一方时，以该类实际要求决定能否分类。 |
| 网络活动 | 两端身份和端口、协议、方向、累计包数和字节数 | 增加 `traffic.bytes_in / bytes_out` 表示该条记录报告的流量，`connection_info.uid` 用于回查同一连接。注明 in 为目的到源、out 为源到目的；只有来源计数口径吻合时才接受映射。保留 `cumulative_traffic` 表示累计计数。[上游网络流量](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/network_traffic.json) |
| HTTP、DNS | 请求 URL、状态码、用户代理、DNS 查询和响应码 | HTTP 增加实际请求方法、`http_request.body_length` 和 `http_response.body_length`；两类支持连接 UID。DNS 增加 `answers[]`，每项保留 `rdata` 及可用的 `type / ttl`。请求正文、响应正文没有通用必填或默认采集要求。 |
| API 活动 | 操作、服务、来源 IP、结果和云提供商 | 提供 `actor.app_name / app_uid / invoked_by` 等有证据的服务身份；新增 `api.request.uid` 及 `resources[]`。对启用 Cloud Profile 的来源开放 `cloud.account.uid` 和 `cloud.region`。资源、调用主体、API 请求三个标识各自保留。 |

只在规范认可的作用域内开放上述路径。例如 `finding_info.analytic.uid` 单独存在不足以组成合规 analytic；`device.hostname` 单独存在也不足以组成合规 device。数组保留元素类型和对象身份，允许同一漏洞关联多个包；避免把多条来源数据拼成一条虚假的资产或软件记录。[Analytic](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/analytic.json) · [Affected Package](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/affected_package.json)

## 三、对齐表单、中文和发布数据

- **映射页。** 将“系统生成”“有合法回退”“单字段必填”“组合择一”“运营推荐”的行为落实在同一组行组件中。固定项不可误删。可替代行允许更换，提交时按整组判断。推荐项可留空、删除和重新添加，不影响完成状态。推荐与必填同时适用时，按真实约束显示一次。预览和只读详情复用相同字段、顺序与标签。
- **真实值校验。** 填写阶段使用目录定位不可能成立的映射；第三步对全部真实样本调用既有服务端试算。类型错误、数组成员冲突、条件必填缺失就定位到行和样本；无法生成所选事件类时留在本步。合法缺少推荐字段可以预览、保存、发布。继续区分“样本没有该字段”和“字段有值但无效”。真实接入遇到异常沿用现有降级与诊断，不能把样本验证当成未来数据完整的保证。[规则验证](../ingest-rule-validation/spec.md)
- **术语审核。** 对目录中的类、类别、字段及枚举逐项对照英文定义，按类审核同名字段的实际含义。枚举中英文相同的“路径＋英文名称”当前有 56 组，逐一分为协议标识、专有名称、可翻译词语并校订。保留专业缩写；纠正普通英文回退、网络类别英文覆盖及可能误导方向的计量名称。产品维护者和一位安全运营使用者以实际日志复核有歧义的词，结果写回契约源。在 Ingest README 说明维护入口，Web 仅维护控件与错误文案。
- **机器消费。** 同一目录提供类号、标准路径、值域、单位、数组结构、可写性、数据来源与条件。Web、归一化和查询/Agent 共用该契约。敏感的命令行、URL 参数、标头及源标识沿用现有访问和脱敏边界。推荐映射不改变日志记录与权限策略。
- **开销。** 标准解析、对象展开和约束编译放在生成目录或编译规则时。每条事件仅验证该规则实际产出的对象和数组，沿用接收大小、元素数量与输出限制；同一事件的确定输入可重复验证。候选字段先进入既有 OCSF JSON，保持现有 ClickHouse 写入与查询热路径；物理列、索引和统计任务需要具体查询与测量依据。该项无需新增 PostgreSQL 表、远端字典服务或模型调用。

## 四、验收

| 验证层 | 方法及通过条件 |
|---|---|
| 上游差异 | 复用 CI 锁定版本和编译器。为每个发布类比较公共与类特有 required、所有已开放对象的子约束、Profile 作用域、数组、枚举和上游英文。平台扩展独列。人工推荐必须指向本类可写字段并有调查用途；任何未经说明的差异均定位到类和路径。 |
| 独立发布校验 | 用实际 pipeline 输出运行现有 `check_published.py`，加入上游组合条件。每个业务类要有最小合规样本、常见运营样本和违反本类条件的反例；0 类验证兜底来源，3001 核对退场。对发布 JSON 移除 HTTP 两侧、在同一漏洞元素同时给 CVE/CWE，独立校验须拒绝两者。 |
| 规则和数组 | HTTP 请求、响应分别可通过，只有顶层方法且没有任何一侧应失败。CVE、公告、CWE 各自通过，缺 UID、两者并存拒绝。DNS NXDOMAIN 可无应答；CNAME 加 A 两条应答可各自保留值和 TTL。进程作操作者、服务调用 API 可通过，只有端口不能充当端点。可选字段缺失不影响输出，手动填写非法值仍要诊断。 |
| 产品流程 | 用真实 Web 和 API 验证一条薄 HTTP 日志和一条有多个应答的 DNS 日志。删掉推荐项可保存；缺必填组时停在第三步并指向可修复的字段；修复后查看、编辑和重新打开规则均一致。检查中文、英文、键盘选择与窄屏。 |
| 发布到检索 | 复用隔离接入与实际 Kafka、ClickHouse，按事件 ID 加时间窗回读。在发布与存储 JSON 中比较原始事件 ID、受影响资源、父子进程、DNS 一对多和时间来源。验证失败来源、成功事件、缺省、0、false 均可区分。通过回读回答需求表中的调查问题，记录能利用的证据和缺失项。 |

按“契约与独立反例 → 逐类开放字段 → 向导与术语 → 入流回读”实施。沿用现有流水线和测试分层。完成每一类，要能同时说明最低有效输入、默认推荐的依据，以及输出对下游意味着什么。[现有 OCSF CI](../../../.github/workflows/ci.yml) · [测试分层](../../development/testing.md)

## 验收记录

- 从真实解析管道导出 23 条事件。12 个目录类均有基础样本，11 个具名类另有一条调查样本。用锁定的 OCSF 编译产物独立校验全部通过。删掉 HTTP 的请求和响应、给同一漏洞同时填入 CVE 和 CWE，独立校验均拒绝。
- 将这 23 条消息发送到隔离 Kafka 主题。用实际事件写入进程消费，按事件 ID 和毫秒级事件时间在 ClickHouse 逐条回读，23 条原始 JSON 均一致。覆盖来源 ID、父进程 UID、受影响资源、多条 DNS 应答、漏洞软件包、数值零和布尔假。
- 浏览器从创建解析规则、配置 HTTP 接入到发送日志，分别验证了仅含请求方法的 HTTP 活动和含两条应答的 DNS 活动。
- 中文已与锁定的上游定义逐类校对。本轮未取得安全运营人员对歧义词的人工复核，保留此项签认。
