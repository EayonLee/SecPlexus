# 事件字段覆盖与映射要求

本文中的提交链接指向当时审查的实现。当前 Ingest 的可执行入口及数据契约见[模块说明](../../../src/apps/ingest/README.md)。

状态：已实现，术语的运营人员复核待完成。标准基线为 OCSF 1.10.0。范围覆盖 Ingest 当前目录中的全部事件类，以及 Web、Kafka、ClickHouse 和下游分析共同使用的字段契约。[实施计划](plan.md)

## 审查结论

实施前按类逐项核对了当时目录的 525 个字段条目，共 107 个不同路径。381 个标准条目的路径、逻辑类型、字段自身的数组标记和枚举编码与锁定编译产物一致，另有 144 个按类重复发布的平台扩展条目。使用该编译产物执行 `generate.py --check` 通过。差距主要在对象如何组成、调查需要的字段能否映射，以及界面能否准确表达它们。[契约源](../../../src/apps/ingest/schema/events/event-contract.json) · [生成目录](../../../src/apps/ingest/schema/events/catalog.json) · [锁定的上游源码](https://github.com/ocsf/ocsf-schema/tree/2d209039d9c476ab76e83fb58b6f99374d40a994)

| 已核实的问题 | 对接入和调查的影响 |
|---|---|
| 设备身份、操作者和目标用户的合法表达被收窄。文件、进程和 API 类目前只能用账号名或用户 ID 满足操作者要求。 | 后台进程或云服务发起的操作可能有可靠身份，却配置不了有效规则。为通过校验随意填一个账号，会把后续调查引向错误的人。[上游 Actor](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/actor.json) |
| 漏洞数组目前只收取 `cve.uid`、标题和严重性，并要求每项有 CVE。上游允许漏洞公告、CVE、CWE 三者恰有其一。 | 只有厂商公告的漏洞无法正确接入；同一来源同时提供多种标识时，要按上游结构保留主标识和有明确语义的关联信息。[上游 Vulnerability](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/vulnerability.json) · [现有对象转换](https://github.com/EayonLee/SecPlexus/blob/837fefdfab8a436508b88b4b9e5098bed6266efe/src/apps/ingest/internal/normalizer/contract.go) |
| 当前目录没有 DNS 应答、来源事件 ID、进程的父进程 UID，以及网络活动的单次流量字节数；已有的是累计流量字段。 | 无法从标准字段直接回答“这个域名返回过哪个 IP”“这条发现对应厂商哪条记录”“是谁启动了这个进程”。单次与累计流量混用还会导致重复统计。[已发布字段](../../../src/apps/ingest/schema/events/catalog.json) |
| 向导会把约束各分支的代表字段加入固定行。发布样本校验器校验了类型、枚举和 required，但没有把上游对象的 `at_least_one`、`just_one` 转成校验条件。 | 页面容易让人理解为某个代表字段必填。现有样本即使通过发布校验，也无法单凭这个结果证明互斥和替代条件正确。[映射行](../../../src/apps/web/src/spx/pages/rule-mapping-rows.tsx) · [发布校验器](../../../src/apps/ingest/schema/events/check_published.py) |
| 网络类别英文被本地覆盖为 Network Events。部分中文枚举仍显示 Inbound、Outbound、Interactive 等普通英文词。账号变更 3001 已被上游弃用。 | 人工选择和按标准目录查询时会看到不同词汇；新规则误选旧类后，活动编码还可能具有不同含义。[上游类别](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/categories.json) · [账号变更弃用说明](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/iam/account_change.json) |

在临时目录运行现有发布样本测试，实际生成的 12 条事件均通过现有发布校验器。随后分别移除 HTTP 事件的请求和响应、在同一漏洞元素内同时提供 CVE 和 CWE，两条不合规样本也都通过了这个校验器。该结果复现了 CI 校验缺口；规则保存和实际归一化有各自的检查，应分别验收。[发布样本测试](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/pipeline/published_corpus_test.go) · [发布校验器](../../../src/apps/ingest/schema/events/check_published.py)

## 所有事件都具备什么

OCSF 基础事件有七个无条件必填的顶层字段。下面同时列出它们的来源和平台自己的保证。标准约束作用于最终输出；一个合法的自动值可以满足必填。原始日志里缺失的身份、地址、漏洞编号、成功或失败结果均不得猜测。[Base Event](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/base_event.json) · [Metadata](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/metadata.json) · [实际事件组装](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/pipeline/pipeline.go)

| 最终输出 | 来源 | 映射页的行为 |
|---|---|---|
| `class_uid`、`category_uid`、`type_uid` | 基础配置选择事件类。平台确定类别，用 `class_uid × 100 + activity_id` 得到事件类型标识。 | 系统生成，可在结果中核对。 |
| `activity_id` | 根据来源动作选本类枚举；已知设备只产一种动作时可设规则默认值。无可靠动作时使用该类标准的 0（未知）。 | 固定展示、允许映射。HTTP 方法、登录动作、用户管理操作各有自己的枚举。 |
| `time` | 优先日志中的事件发生时间，按 UTC 毫秒输出。无发生时间时可使用接收时间；保留 `metadata.spx.time_source` 和实际接收时间。 | 固定展示，可选来源时间。分析者可以分辨设备时间和接收时间。 |
| `severity_id` | 按来源严重程度映射；无可靠值使用 0（未知）。 | 固定展示、允许映射。未知与低严重程度分别统计。 |
| `metadata` | 必须含版本 `version`、产生日志的产品 `product`。产品对象要求名称或 UID 至少一个。现有发布器可从接入配置补产品名、厂商，缺少产品配置时使用内置产出方信息。 | 复用接入配置；有可信来源时可映射支持的产品字段。验证链路明确区分来源产品与平台自产的诊断记录。 |
| `metadata.uid` | **平台额外保证**的事件 ID。OCSF 将它列为可选，SecPlexus 为每条正式发布事件赋值。 | 系统生成、禁止映射。来源系统分配的事件 ID 建议开放 `metadata.original_event_uid`；发现 ID、连接 ID、Kafka 位移各保留原语义。 |
| 接入与处理信息 | `metadata.spx` 保留接入、接收时间、解析状态及适用的规则修订，可从输出追查处理链路。 | 系统填写。公共可选字段中默认展示 `message`、`status_id`；来源事件 ID 开放映射，调查需要回查来源时选用。 |

## 各事件类的最低要求和推荐项

下表列出七个公共字段之外的要求。**默认推荐**表示映射页预列且可删除，留空仍能继续。若某项也是合法的必填组成员，用户可改选同组的其他成员；只在整组没有有效输出时阻止继续。**供添加**表示字段有用途，但默认无需占一行。表内同时包含现有字段和本次拟补字段，新增路径见实施计划。数组记号 `[]` 表示原事件中的数组元素。

| 事件类 | OCSF 对该类的最低要求 | 默认推荐及调查用途；其余按需添加 |
|---|---|---|
| 0 基础事件 | 仅公共要求。平台用它表达未分类记录，不作为普通新规则的事件类型选项。 | 保留来源、时间依据、诊断状态和事件摘要，供排查为什么没有归入具体类。 |
| 1001 文件系统活动 | `actor`、`device`、`file`。文件要有 `name` 和 `type_id`。 | 默认文件路径、操作者或发起进程、设备身份；文件大小可选配。供添加文件哈希，连同算法保存。适合回答“哪台设备上的哪个进程改了哪个文件”。 |
| 1007 进程活动 | `actor`、`device`、`process`。进程满足 `pid / uid / cpid` 任一；提供可执行文件对象时再满足文件约束。 | 默认进程名称、命令行、进程 UID、父进程 UID；供添加父 PID、映像路径及哈希。进程 UID 可用时优先关联，只有 PID 时结合主机和时间，避免 PID 重用造成误判。 |
| 2002 漏洞发现 | `finding_info.uid` 和 `vulnerabilities`。平台要求数组非空；每个元素只选 `advisory / cve / cwe` 中的一种，该对象均要求 `uid`。 | 默认发现标题、受影响资产或资源、发现状态；软件包名和版本随同一漏洞项保存。置信度供有评分的来源选用。发现 ID 用来追踪同一发现的更新，与 CVE 编号分别保存。 |
| 2004 检测发现 | `finding_info.uid`。发现的目标、置信度和告警信号均无统一必填要求。 | 默认发现标题、受影响资源、置信度和发现状态。供添加检测规则标识、来源是否标记为告警信号。有效果的研判应能回查原发现、核对目标及依据。 |
| 3001 账号变更 | 当前目录仍收录，`user` 必填。OCSF 从 1.9.0 起指定 3007 继任。 | 新建使用 3007；审查期间按 3001 原枚举解读已有样本。两个类的活动码 2 分别表示启用、更新，不能通过替换类号转换含义。 |
| 3002 认证活动 | `user`，并且 `service / dst_endpoint` 至少一个。服务以名称或 UID 标识。 | 默认账号、目标服务或端点、来源 IP、登录类型和认证结果。认证协议、多因素认证、会话 ID 供添加。登录失败也是可成功解析的有效事件。 |
| 3007 用户管理 | `user` 表示被管理的用户。账号对象、用户名、用户 ID 任一可满足用户身份。 | 默认目标账号、操作者、来源 IP、操作结果。权限变更时可添加 `privileges`，需要核对变更前后时可添加 `updated_user` 的适用字段。禁止把目标账号自动复制给操作者。 |
| 4001 网络活动 | `src_endpoint / dst_endpoint` 至少一侧有身份。若输出 `connection_info`，要有 `direction_id`；现有实现可补标准未知值。 | 默认源和目的 IP、端口、传输协议、单次收发字节数。有主机名可替代相应端点身份。供添加连接 UID、方向和累计计数。聚合前需明确字节方向及计数口径。 |
| 4002 HTTP 活动 | `http_request / http_response` 至少一侧。有响应必须有 `code`；有请求 URL 必须有 `url_string / path` 至少一个。单独记录请求方法可以构成请求对象；顶层 `activity_id` 本身不能构成该对象。 | 默认方法、请求主机、路径或 URL、响应状态码、客户端 IP、用户代理。供添加目的 IP 及请求、响应正文长度。支持只有请求或只有响应的日志，均无需正文。 |
| 4003 DNS 活动 | `src_endpoint / dst_endpoint` 至少一侧。当出现 `query` 时须有 `hostname`；每个已提供的 `answers[]` 要有 `rdata`。 | 默认客户端、DNS 服务端、查询名、记录类型、响应码和应答记录。保留一问多答及不同记录类型；NXDOMAIN 可以没有答案，CNAME 等记录允许非 IP 的值。 |
| 6003 API 活动 | `actor`、`api.operation`、`src_endpoint`。来源可以是服务身份。若使用 Cloud Profile，按该 Profile 校验 `cloud.provider`。 | 默认操作名、服务名、调用方、来源端点、结果和请求 ID。云账号、区域、目标资源供有相应信息的来源添加。一次 API 请求可用请求 ID 回查，不能把服务身份编成人类账号。 |

对象约束在对象出现时生效。设备需要类型和一种有效身份，可选 IP、MAC、UID、设备名、主机名、实例或接口标识等。网络端点有自己的身份集合，单独端口无效。操作者允许用户、进程、IAM 角色、调用服务、会话或应用身份等；若选择进程，仍须满足进程自身的约束。用户内的账号对象、服务和资源对象同样有自身身份要求。实现从锁定对象定义提取这些条件，界面优先提供已支持且在日志中有意义的选择。[设备](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/device.json) · [网络端点](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/network_endpoint.json) · [用户](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/user.json) · [HTTP 活动](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/network/http_activity.json) · [全部事件类](https://github.com/ocsf/ocsf-schema/tree/2d209039d9c476ab76e83fb58b6f99374d40a994/events)

## 推荐项的业务依据

- **网络调查。** Zeek 的连接、HTTP、DNS 日志实际提供端点、连接标识及各协议字段。HTTP 官方样例有方法、主机、URI、状态码和正文长度，DNS 样例有查询和答案。以它们验证从访问记录定位域名解析结果；不同日志间以实际连接身份及时间关联，域名相同不足以归为同一连接。[Zeek 连接日志](https://docs.zeek.org/en/current/reference/logs/conn.html) · [HTTP 日志](https://docs.zeek.org/en/current/reference/logs/http.html) · [DNS 日志](https://docs.zeek.org/en/current/reference/logs/dns.html)
- **主机与身份调查。** Sysmon 记录进程 GUID、父进程、命令行及映像哈希；Windows 账号创建审计分别记录发起者和新账号。以这些证据选取进程链、文件来源、账号操作字段。上游没有记录操作者时，如实保留身份缺口。[Microsoft Sysmon](https://learn.microsoft.com/zh-cn/sysinternals/downloads/sysmon) · [Windows 审计事件 4720](https://learn.microsoft.com/en-us/previous-versions/windows/it-pro/windows-10/security/threat-protection/auditing/event-4720)
- **漏洞、检测与云审计。** Wazuh 将资产的软件清单与漏洞信息关联；Security Hub 允许来源持续更新同一发现；CloudTrail 区分事件、请求、调用身份及资源。分别用来验证包版本与资产对应、发现生命周期、云操作回查。它们为字段的使用价值提供实例；输出路径和编码始终取自 OCSF。[Wazuh 漏洞检测](https://documentation.wazuh.com/current/user-manual/capabilities/vulnerability-detection/how-it-works.html) · [Security Hub 发现](https://docs.aws.amazon.com/securityhub/latest/userguide/securityhub-findings.html) · [CloudTrail 字段定义](https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-record-contents.html)

## 中文名称与下游解释

| 场景 | 采用的表达与审查要求 |
|---|---|
| 类别与事件类同名 | OCSF 类别 4 和事件类 4001 的英文原名均为 Network Activity。恢复目录权威英文；中文用「网络活动」，用分组层级区分，在需要单独解释时使用「网络活动类别」「网络活动事件类」。同理保留「系统活动」「身份与访问管理」。 |
| Findings 与状态 | 「安全发现」是平台中文用词，中文厂商文档也有「调查发现」译法。漏洞发现、检测发现各自保留类名。发现类的 `status_id` 沿用「发现状态」，活动类沿用「操作结果」，平台内部解析状态独立。展示 `is_alert` 时说明是来源给出的告警信号。[AWS 中文用例](https://docs.aws.amazon.com/zh_cn/securityhub/latest/userguide/securityhub-findings.html) |
| 身份与标识 | 显式区分「操作者账号」「目标账号」「来源事件 ID」「事件 ID」「发现 ID」「请求 ID」。HTTP 规范名称、GET、TCP、CVE、Kerberos 等保留行业拼写。网络方向的 Inbound / Outbound 用「入站 / 出站」，登录类型的 Interactive / Remote Interactive 用「交互式登录 / 远程交互式登录」。同一路径在不同事件类的枚举必须按类解读。 |
| 容易选错的近义字段 | 现目录把 `process.uid` 译为「进程 ID」，容易与 `process.pid` 混用。建议分别显示「进程唯一标识」「进程 PID」。DNS 的 `rcode` 是响应码名称，`rcode_id` 是响应码数值，两者统一使用「响应码」。`class_uid` 用「事件类 ID」，`type_uid` 用「事件类型 ID」，详情解释后者包含具体活动。接入簿记字段 `metadata.spx.input_id` 统一叫「数据接入 ID」。 |
| 字段类型、单位和来源 | 面向下游发布标准路径、原英文、专业中文、逻辑类型、数组层级、编码及单位；记录哪些值由系统回退。分析人员和 Agent 从同一目录读取。没有观察到 MFA、成功、漏洞或响应时，用缺失或标准允许的未知表达，保留真实的 `false` 和 `0`。 |

验收以人工和程序能回答同一组问题为准：事件何时发生、时间有多可靠、谁对什么做了什么、结果如何、可用哪个标识回到原始证据。字段缺失时，两者都应能判断证据不足。无需引入 AI 补全、评分引擎或新的存储服务。
