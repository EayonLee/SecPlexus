# 解析规则、字段映射与类型扩展

状态：已批准，进入发布前验收。本文定义单页工作台、VRL 解析、OCSF 标准化、原始日志留存和真实接入的验收边界。

[工作台设计](workbench.md) · [实施与验收](plan.md) · [当前架构审查](architecture-review.md) · [竞品及开源证据](research.md) · [23 条样例观察](yaojian-evidence.md)

## 系统边界

平台原始数据进入 Ingest，经协议分帧、规则匹配、字段解析、补充、映射和校验，产出有可追溯身份的标准事件。告警生成、聚合、降噪、研判、工单、处置和数据权限由各自服务拥有。本轮 Ingest 只交付设备事实、来源与证据、事件字段以及用于修复接入的诊断。设备上报的安全发现可按 OCSF Detection Finding 接入。研判状态、处置结论、规则命中后的告警状态归未来告警和调查对象。

## 可操作的业务流程

一个接入绑定一条规则。一条规则采用一种解析方式，按需选择多个 OCSF 输出事件类。同一来源的不同报文可以进入不同类，一条报文也可以输出多个有序候选。操作员在同一页完成基础信息、解析配置和字段映射。

| 概念 | 定义 | 示例 |
| --- | --- | --- |
| 接入协议 | 日志如何到达及划定边界 | HTTP、Syslog、Kafka |
| 日志格式 | 原始报文如何编码 | JSON、CEF、键值对 |
| 解析方式 | 规则用什么实现解码和提取 | VRL，机器值 `vrl` |
| 输出事件类型 | 标准事件代表哪种安全观测 | HTTP 活动、DNS 活动 |
| 匹配条件 | 原始报文是否进入当前绑定规则 | 原始报文包含设备标识 |
| 字段映射 | 将该事件类的源字段写到哪个标准路径 | `/request/url/path` → `http_request.url.path` |

```mermaid
flowchart LR
  Source["HTTP / Syslog / Kafka"] --> Raw["分帧、认证与原始报文"]
  Raw --> Archive["按接入策略留存 raw_data"]
  Raw --> Match{"匹配条件"}
  Match -->|不匹配| Skipped["跳过并计数"]
  Match -->|匹配或未配置| Parser["执行 VRL · 提取源字段"]
  Parser --> Add["应用规则补充字段"]
  Add --> Map["按事件类应用字段映射"]
  Map --> Check["生成平台字段 · 校验 OCSF 和存储约束"]
  Check -->|通过| Publish["Kafka 标准事件 → ClickHouse"]
  Publish -.->|按来源记录 ID 回查| Archive
  Check -->|候选错误| Diagnostics["诊断"]
  Parser -->|报文错误| Diagnostics
```

### 匹配条件

匹配发生在当前接入协议分帧及 UTF-8 校验之后、任何 VRL 变换之前。首版只开放输入一致可用的原始报文字段 `message`。包含、不包含和正则匹配使用原始文本；测试样例和在线执行使用同样的字段、算子与实现。存在性运算等确有可缺失的解析前字段后再开放。

空条件接受所有报文。同一行的多个值按任一命中计算，不包含按所有给定值均未出现计算。多行条件由一个「全部满足 / 任一满足」开关控制，只有两行以上才显示。限制行数、每行值数、文本长度和编译预算。正则用 Rust `regex` 与当前 VRL 兼容的语法子集，直接输入模式文本，发布前编译。反向引用和前后瞻作为字段错误定位，提示可用模式例如 `error\d+`。匹配器只负责判断，编译时无需执行 VRL 脚本。 [Rust regex 源码](https://github.com/rust-lang/regex/blob/fde4946d4a3cb367338a21493ec91ec7106a12b4/src/lib.rs) · [Vector VRL 表达式](https://vector.dev/docs/reference/vrl/expressions/)

未命中记为 `skipped`，不执行解析、不生成 Event，与解析失败分别计数。Kafka 可在已确定跳过且完成适用留存后推进位点；Syslog 无业务回执，记录该接入窗口内的跳过计数。设备 HTTP 批次区分 `accepted`、`skipped`、`rejected`，已处理前缀长度为前两项之和，确认失败只重试剩下的后缀。`accepted` 表示接入已确认处理，候选是否归一化成功由事件和诊断给出。重试或诊断按照失败类型处理，匹配判断本身不产生高频逐条失败日志。

### 解析与映射的输入输出

VRL 输入使用原始文本和 UTC 接收时间，留存副本独立于脚本。脚本返回一个候选对象或有序候选数组，每项为 `{fields, class_uid?}`。源路径使用 JSON Pointer，支持带点号或转义字符的键、嵌套对象与数组下标。对象内的数组保留原结构，只有脚本返回候选数组时才拆成多个事件。候选上限、下标及失败位置在预览和在线一致。单事件类可省略分类，多事件类的每个候选必须显式选择已声明的 `class_uid`。已命中但零候选、分类缺失或不支持时产生诊断，有效候选可独立发布，坏候选保留原下标。设备有多个报文版本且都输出同一个 OCSF 类时，VRL 统一成同一组源字段，由该类唯一一套映射写入标准路径。 [RFC 6901](https://www.rfc-editor.org/rfc/rfc6901) · [Vector Remap 的多输出语义](https://vector.dev/docs/reference/configuration/transforms/remap/)

映射按类查找唯一配置，标准目标路径从目录选择。映射表提供「标准字段」「源字段」「原字段值」「默认值」和必要的行操作。「原字段值」来自当前样例及候选的 VRL 输出，保留映射前的 JSON 类型，只读，来自运行结果。「默认值」单独配置。源路径缺失时才使用默认值，明确的 `0`、`false`、空字符串、`null` 按目标约束处理。非法类型和非法枚举保留错误。首版支持源字段、固定类型值以及允许字段上的显式接收时间策略。厂商枚举、时间转换和对象组装归 VRL。标准字段父子路径冲突或重复目标拒绝保存。源值和默认值使用同一标准字段类型和范围校验。

输出选择器按业务大类组织，可以按邮件、端点、网络等常用名称检索。保存的是 OCSF `class_uid` 和标准路径。源端输出有真实活动或设备告警依据时分别映射到相应类。平台检测、告警合并、人工处置、访问控制和 AI 研判由消费模块负责，输入和结果通过事件 ID、来源和证据关联。归一化阶段提供可检索的时间、来源、实体、动作、结果及其稳定语义。数据权限按已认证接入及平台策略派生，规则脚本无写入权限。详见[下游能力与字段归属](research.md#下游能力与字段归属)。

首版语料范围需要 VRL 支持 JSON、多层封装、Syslog、键值、正则和有引号的 CSV。用引擎已有函数，按语料开放白名单。统一使用 VRL 解析这些格式。脚本长度、单记录输入、深度和数值、输出数量和字节分别有预算。内置规则及格式示例提供已验证 VRL 起点，运营可直接试算、加固定字段和映射，复杂报文能力由对应脚本与真实语料提供。CSV 引号内换行等依赖帧边界的输入按实际传输验证。 [参考样例和实现差距](research.md#当前代码的确认结果)

### 解析后补充字段

同一份输出字段集合来自 VRL 和规则的可视化常量，两者随整条规则保存和编译。脚本可以根据报文动态生成字段，也可以输出固定值。解析结果区的「添加字段」保存为 `additional_fields`，每项包含 `name` 和带类型标记的 `value`。首版添加顶层标量字段，表单提供字符串、整数、小数、布尔值。整数和小数在编辑请求中使用有类型的十进制文本，服务端一次校验范围、精度和类型后转换为运行值。默认值复用同一字面量表达。预览回传实际类型和无损显示值，避免浏览器改变超过安全范围的整数。运行时按实际类型传值，数组和对象由 VRL 产生，也可选作源字段。可视化字段应用到本规则的每个有效候选，运行顺序为 VRL 输出 → 补充字段 → OCSF 字段映射。条件性值在 VRL 中处理。

字段名在同规则内唯一，保留原始大小写。可视化补充项纳入定义字节、字段数量和候选输出预算。源字段原值按候选位置返回，重复字段与保留目标由服务端判断。与同名脚本输出冲突时标出字段和候选，产生可定位的配置或运行诊断，不覆盖任何一个值。保存或更新补充字段后，前端不能把浏览器里的临时值当作已生效结果。调用同一后台字段处理阶段获得结果，必要时复用同一脚本和样例的服务器结果。脚本生成、手动补充与标准字段默认值均由在线执行复现。

补充字段适合给所有候选提供稳定的业务值。映射行默认值仅在特定源路径缺失时兜底。固定厂商、产品、规则名称和运行上下文由平台注入到 Event，映射界面只读展示其由来。VRL 与可视化字段都没有修改平台元信息或下游研判状态的权限。

### 规则元信息和事件溯源

| 业务值 | 规则 API、代码与 PostgreSQL | Event 中的权威路径 |
| --- | --- | --- |
| 名称 | `name`，必填 | `metadata.transformation_info_list[].name`，写入本次生效的解析规则名称 |
| 厂商 | `vendor_name`，必填 | `metadata.product.vendor_name` |
| 产品 | `product_name`，必填 | `metadata.product.name` |
| 描述 | `description`，可选，空白归一为 SQL NULL | 规则管理和搜索 |
| 实际规则标识与版本 | 规则资源 ID、`version` | 同一 `transformation_info_list` 条目的 `uid` 记录规则 ID，`metadata.spx.parsing_rule_version` 记录当时的执行版本 |

`metadata.product` 是报告该事件的产品。接入绑定的规则声明支持的来源厂商和产品，同一上报产品的多种格式可共享此身份。第三方 SOC 上报的告警按实际报告产品归属，告警中的其他产品按其事件关系映射。用真实设备和样本确认绑定，新增不同报告产品时绑定其对应规则。前端中文统一显示「厂商」「产品」。配置表单、列表、搜索、内置内容、模板、Rust、Web、SQLx、ClickHouse 投影、日志和文档统一采用这套词汇。接入通过现有绑定读取厂商和产品，避免另存一份可任意修改的身份。运行时从被选定规则的快照统一构建元信息，覆盖 HTTP、Syslog、Kafka、草稿试算和已保存试算。规则更名或重绑后，已生成事件依旧能看到当时实际使用的名称；Kafka 已准备位点重试沿用执行快照。

`metadata.transformation_info_list` 的单条转换记录还可表达 `lang`（VRL）和执行产品（SecPlexus Ingest）。转换时间和链接仅在有真实、可靠的记录时填入。上游 `metadata.log_name` 是日志或消费者可识别的日志名称，`log_provider` 是日志记录服务，`log_source` 是来源系统或组件。保留各自语义。删除产品元信息在 `metadata.spx.vendor`、`metadata.spx.product` 的重复定义。使用标准转换记录后，平台扩展只保存标准缺少的版本和运行关联信息。ClickHouse 的 `vendor_name`、`product_name`、`parsing_rule_name` 是从上述路径生成的查询投影。API 和 Web 从同一定义读数据，写入路径拒绝脚本或映射覆盖。 [OCSF 元数据](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/metadata.json) · [产品对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/product.json) · [转换信息对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/transformation_info.json)

### OCSF 和平台契约

沿用锁定的 OCSF 1.10.0 上游及现有事件契约。当前生成目录有 14 个事件类。以 [事件契约源](../../../src/apps/ingest/schema/events/event-contract.json) 和锁定的上游文件作为唯一权威定义，经生成发布目录；编辑器调用已有 `/event-schema` 和按类查询，运行时和归档消费同一版本。平台要求、运营推荐、显示名、别名和权限归属与上游正式要求分别表达。 [OCSF 字典](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/dictionary.json) · [HTTP Activity](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/http_activity.json)

- 保留上游字段的路径、类型、基数、单位、枚举以及条件。必填和条件由规则及运行时验证，运营推荐按归因、关联、聚合、降噪和调查所需的场景用例维护。以 HTTP 请求方法、状态和端点，DNS 查询名、类型和响应码，认证账号、活动和结果作首批检查。新增类或字段要过上游对照和真实语料测试。
- 平台生成 UID、来源身份、接收时间、标准/契约版本，按类和活动派生分类 ID。目录明确区分「平台生成」「可映射」「可由规则显式指定默认来源」。例如事件发生时间优先使用真实发生时间，只有明确设置才用接收时间；严重程度优先映射来源，在确实缺失时可显式选择标准允许的「未知」。实体身份或类特有的必填内容不得伪造通用默认值。
- 对照 [现状审查](architecture-review.md#模型与标准)消除事件时间等预览通过、投影拒绝的分歧。标准字段、诊断与存储投影使用同一定义，物理字段和索引仍归 ClickHouse 仓储。目录修订影响编辑提示，事件契约版本定义实际的字段语义。内部事件契约管理 `metadata.spx` 扩展及版本，纯 OCSF 导出仅投影 1.10.0 上游字段，分别执行结构验证。规则可追溯的标准产品和转换条目在导出中保留。 [OCSF 扩展规则](https://github.com/ocsf/ocsf-docs/blob/main/overview/understanding-ocsf.md#extensions)未知厂商字段可在授权原文回看，经确认有独立检索需求再选择可表达其语义的标准字段或受控扩展。

### 邮件活动的发布检查

以 OCSF 1.10.0 Email Activity（4009）纳入目录和首批邮件验收。基础必填如事件时间和严重程度按上游来源和显式默认策略校验。此类还要求 `activity_id`、`direction_id`、`email`，其中 `email` 应满足邮件头 `email.from` 或 `email.to` 至少一项。顶层 `from`、`to` 为传输信封，不能代替邮件头；网关日志只提供信封地址时记录实际缺口，保存与实收验收当中验证是否能补充邮件头。方向确实无法获得时可显式选标准枚举「未知」。 [Email Activity](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/email_activity.json) · [Email 对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/email.json)

页面在「必填／条件」之后默认显示适用的运营推荐字段。邮件优先收发件人、`email.message_uid`、`email.subject`、`message_trace_uid`（跟踪场景）及传输结果。首批模板验收必须证明源端已提供的核心推荐字段真实映射，包括可用的收发件人、消息 ID、主题与跟踪标识。无法获得时逐项标明限制。用例检查跨节点追踪、按收发件人和时间查找、关联附件与链接。仅当前样例实际提供时映射相应字段。邮件头、SMTP 信封、邮件线程 ID 与邮件服务跟踪 ID 各自独立。邮件对象的附件和链接使用 `email.files[]`、`email.urls[]`。VRL 可先组成对象数组，映射整项数组并校验每个成员的嵌套条件。OCSF 已弃用 Email File Activity 和 Email URL Activity，邮件正文与原始 MIME 只在来源提供且授权时从原文查看。 [附件类替代声明](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/email_file_activity.json) · [URL 类替代声明](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/events/network/email_url_activity.json)

### 原始日志与 HTTP 报文

- OCSF 1.10.0 定义的完整原始日志字段是 `raw_data`，类型为字符串且可选。SecPlexus 的原文表和接口使用同名，ClickHouse 按原字节保存，授权查看 UTF-8 原文和 OCSF 导出时按原义输出 `raw_data`。任意字节下载经独立授权。HTTP 按请求体模式划分记录，NDJSON 以一条非空行内容为一条，JSON 批对象或数组是一个完整输入记录。Kafka 以一个消息 value 为一条，TCP/UDP Syslog 按对应帧或数据报确定边界。扣除明确的传输分帧边界后，在解码、去空白、匹配、VRL 和字段映射前捕获字节。业务报文中的换行、空格、转义和头部内容保留。解析失败和匹配跳过的接收记录也按同一策略归档。未通过接入鉴权或突破接入字节预算的请求按入口拒绝和计数。
- 详情中按事件的 `source_record_id` 读取单独留存的 `raw_data`。同一输入生成的多个事件共享这一份原文。解析失败可从接入诊断关联原文。标准事件流和常规列表传输精简后的 OCSF 事件。经授权导出原文且可无损表示为字符串时，可按 OCSF 1.10.0 将其放进 `raw_data`。这套标准的 `message` 用于可读摘要，`metadata.original_event_uid` 用于设备原生 ID。可选的大小和摘要按同一份实存内容计算。 [OCSF 原文定义](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/dictionary.json#L6311-L6325) · [OCSF 元数据](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/metadata.json#L82-L90)
- HTTP 活动的请求／响应体来自设备日志中实际携带的正文，接入请求自身的令牌和头部不会被归到设备 HTTP 活动。用 VRL 从可识别的正文解析出确有检索、关联和判断需要的值。请求与响应、头部与正文始终独立，可保留重复头名和数组。OCSF 1.10.0 可承载请求和响应头、类型、正文长度等相应标准字段，完整正文从原始记录回看。只有设备可靠给出真实字节数，或所见正文完整且可确定编码时，才填标准正文长度。原文能定位到请求／响应体时才在详情分开展示。源格式的定位信息随解析结果关联到来源记录，只保存路径等可复核的定位信息。读取不依赖重跑当前版本的脚本。设备只报告摘要、长度、截断内容或根本没发正文时，按事实标示。 [HTTP 请求对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/http_request.json) · [HTTP 响应对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/http_response.json)
- 接入配置明确原文留存开关、保留期限和最大原文字节，新增接入默认关闭，部署限制与单条接入策略共同约束。完整留存须显式开启并授权。达到留存上限、服务暂不可用、等待落库、过期和设备没提供正文均有独立结果。已接受用于解析但超出留存限额的记录继续处理，并记录原文未留存原因。留存的字节禁止静默截断或重排。脱敏展示标记为脱敏，原文查看和下载单独按权限校验，审计只留身份与结果。平台从可信原文字节唯一控制 `raw_data`，VRL 和字段映射不允许写入该目标。常规列表、日志、错误报告以及 AI 上下文默认不给正文。重试新规则从授权原文读取并只做试算，事件补写和触发检测属于后续单独操作。

## Rust、API 和持久化模型

给规则定义一个所有执行入口共用的类型，样例及展示信息独立。下面是定义结构节选，示例展示源路径及显式默认值。实际保存还须通过所选事件类的必填及条件校验。

```json
{
  "name": "示例厂商-Web 日志",
  "vendor_name": "示例厂商",
  "product_name": "Web 网关",
  "definition": {
    "match_conditions": null,
    "parser": {
      "type": "vrl",
      "source": "log = parse_json!(.message)\n. = {\"fields\": log}"
    },
    "additional_fields": [{"name": "deployment", "value": {"type": "string", "value": "edge"}}],
    "event_contract_version": "v1",
    "output_mappings": [
      {
        "class_uid": 4002,
        "fields": [
          {"target_path": "http_request.url.path", "source_path": "/request/path"},
          {
            "target_path": "severity_id",
            "source_path": "/severity_id",
            "default": {"type": "integer", "value": "0"}
          }
        ]
      }
    ]
  }
}
```

| 代码边界 | 职责 |
| --- | --- |
| `parsing_rules/definition.rs` | `RuleDefinition` 聚合匹配条件、`ParserDefinition` 和输出映射。解析器使用 Serde 带标签枚举，当前唯一变体是 `Vrl { source }`。类型从变体派生。行为一致性由 Rust、Zod、SQL 约束及契约样例核对。 |
| `parsing_rules/{matching,vrl,mapping,preview}.rs` | 匹配表达式、VRL 适配、补充字段和映射编译、样例编排。 `CompiledRule` 由定义编译，在线使用版本缓存。VRL 白名单、输入和引擎诊断留在适配层，`spx-vrl` 只负责通用执行。 |
| `events.rs` 及 `schema/events/` | 事件类、字段、约束、平台补全和下游统一标准。接入协议提供上下文，规则准备时校验目录及可映射策略。 |
| `inputs/`、`sources/`、归档仓储 | 通道负责鉴权和报文边界，统一运行链路输出候选结果，Kafka 与其他协议各自承担发布确认。归档分别接收标准事件及原文，管理读取聚合事件和独立留存状态。接入与事件落库复用事件约束。 |
| `api/parsing_rules.rs`、Web、CLI | 共用管理 DTO 及持久化模型边界。仅 Rust 服务端负责执行、校验与身份；Web 渲染同一目录、预览和诊断。CLI 与内置种子走同一规则执行。 |

预览保留当前规则资源和权限。草稿 `POST /preview` 使用带标签的阶段请求。`match` 接收匹配条件及样例，`fields` 另接收解析器及补充字段，`events` 接收完整规则定义、元信息和样例。单条样例的「测试匹配」使用同一匹配器。已保存规则的样例预览从保存的规则和版本派生；保留编辑读写权限、审计事务和乐观版本检查。新 CLI 从规则定义文件和单独的样例输入运行相同阶段，更新现有语料校验脚本和 CI。响应使用稳定诊断码、阶段、样例/候选索引、字段或行列位置，涵盖未命中、编译、执行、分类、映射和规范验证。保存重算，至少一条样例命中且产生有效事件，命中样例的失败阻止保存。标准事件预览用 `uncovered_class_uids` 返回样例未覆盖的声明类。自定义规则可继续保存，随包内置规则每个声明类都须有语料覆盖，并由固定版本的上游 Schema 验证。

| PostgreSQL | 内容 |
| --- | --- |
| `ingest.parsing_rules.rule_definition` | 带标签的完整规则定义 `jsonb NOT NULL`。条件、解析器和映射随同一版本提交和重试。规则元信息、样例、版本、时间和外键仍有各自的列。列表从同一个定义派生类别摘要，返回简要元信息，省去正文。 |
| `ingest.kafka_execution_boundaries.rule_definition` | 当时生效的完整定义快照，随规则 ID、规则版本和接入修订写入原位点事务。编译及重试依赖同一个快照，修改规则不会篡改此前已准备位点的判断、提取或映射。 |
| `ingest.kafka_execution_boundaries.execution_contract` | 捕获整体规则执行语义，初始值 `rule-v1`，与解析器类型、规则版本、OCSF 契约和输出身份分别命名。二进制拒绝未知执行契约。去重身份来自接入、主题 UUID、分区、位点和候选原位置。输出 UUIDv5 使用独立命名 `spx-kafka-output/v1/record` 和 `spx-kafka-output/v1/event/{index}`，为报文诊断、有效候选及坏候选的原索引建立固定向量。 |
| `ingest.kafka_execution_boundaries` 规则元信息 | 快照固定名称、厂商、产品、规则 ID 和版本，与完整定义原子记录。 |
| `ingest.inputs.parsing_rule_id` | 数据接入的单一规则外键，启用时有效。换绑按接入修订和 Kafka 位点生效。 |
| `ingest.inputs` 留存策略与位点快照 | 接入拥有是否留存、保留期限及单条大小设置。Kafka 从执行边界读取已冻结的策略，确认不明后的重试使用首次准备时的接收时间、策略和报文 ID。 |

规则名称、厂商和产品在服务端去除前后空白后非空，按统一字符数上限校验。存储约束覆盖必填、字段长度和合法结构。数据库用 `CHECK (... IS TRUE)` 拒绝缺少必要结构、未知解析类型、空定义及错误 JSON 形状，类型/路径和完整语义由 Rust 在边界验证。索引仍以规则名称搜索、绑定外键及分区位点为主；新字段索引由查询计划验证再加。Kafka 热路径当前每条记录有事务及分区头锁，记录定义加大后的单记录往返、锁等待、快照增长和 p95/p99。以测量决定是否批量准备，保留重试不变量。 [PostgreSQL JSONB](https://www.postgresql.org/docs/16/datatype-json.html) · [CHECK 语义](https://www.postgresql.org/docs/16/ddl-constraints.html#DDL-CONSTRAINTS-CHECK-CONSTRAINTS)

### 原文传输、查询和保留

事件原文 API 处于现有 Ingest 事件资源下，接收事件 ID 及同一事件查询时间窗。后端从已授权事件取得来源记录标识、接入 ID 及接收时间。接入诊断使用自身的授权范围取得相同定位信息。文本按响应契约返回 `raw_data`，无损下载及非 UTF-8 原文走具备原文权限的流式文件响应。原文服务不可用、暂未落库和已过期使用不同状态，页面可据此决定是否重试。

- 已开启留存且满足大小策略的记录，先将原文提交到平台 Kafka 原文主题并收到确认，再发布关联事件或诊断，最后确认 HTTP 或推进外部 Kafka 位点。原文使用 `.ingest.source-records` 主题后缀和 `-ingest-source-records` 归档消费组后缀，由 Ingest 资源契约声明，使用独立 ACL、上限和短期恢复保留。字节在传输模式中显式编码，验证最大 Kafka 消息时计入编码和元数据开销。原文业务保留期限另由存储策略管理。原文不可交付时，HTTP 可重试，Kafka 暂停该分区，Syslog 只可告警和计数。原文确认后标准事件发布失败时，可凭稳定身份重试。源端重试的去重保证按协议声明，外部 Kafka 以来源 ID、主题 UUID、分区和位点识别，未提供稳定重试标识的 HTTP 或 Syslog 只能识别平台内部重试。
- ClickHouse 采用独立 `source_records` 表，逻辑键为 `source_record_id`。以接入 ID、UTC 接收时间和来源记录 ID 限定详情点查，使用 UTC 月分区及 `(input_id, received_at, source_record_id)` 排序键。保留 `raw_data` 字节串、字节数、可选完整性摘要和 `expires_at`。重试写入复用原接收时间及到期时间。落库采用可幂等批写和确定性选取，即使物理合并还未完成，点查也只返回一条逻辑记录。查询立即执行权限与到期校验，TTL 后台负责物理清理。已归档的接入原文回查随结果返回存储的 `expires_at`。读取故障与确已过期分别报告。原文缺行时依据留存决定、期限和归档进度区分等待落库及暂不可用，避免从缺行推断已过期。取原文只在详情显式触发。标准事件归档拒绝携带 `raw_data` 的事件。允许后的查看或下载以 IAM 决定关联原用户和会话，审计确认后才返回原文。 [ClickHouse TTL](https://clickhouse.com/docs/concepts/features/operations/delete/ttl)
- `events` 保留关联 ID、接入 ID、接收时间及有限可查询字段。无原文时，事件或诊断保留可解释的留存策略结果。PostgreSQL 仅管理规则、接入的留存策略和 Kafka 执行边界，策略与规则一同随生效位点冻结。Redis 不保存原文。原文事件数随启用来源事件速率乘保留时长增长，按单报文而非输出数计；事件表按候选输出数增长。写入热路径只增加有界发布和归档批写，读取新增有界点查。实施以真实语料检验消息放大、查询扫描、锁等待、重试、消费积压和磁盘容量。

### 设备数据兼容

兼容范围按来源系统及版本、协议分帧、编码、样例结构、OCSF 产出井然登记。HTTP、Syslog、Kafka 适配器各自处理传输边界。VRL 用成熟函数处理厂商协议里面的格式和字段变化。显式区分缺字段、空值、类型错误、无候选及部分失败。保持原文捕获早于解析；非 UTF-8 至少能按策略留存原字节并诊断，有确定编码和真实用例时增加明确的解码能力。不得在接入热路径用静默截断、猜时区、静默覆盖重复字段、猜类或复制整份原文来掩盖兼容问题。 [参考规则覆盖](research.md#23-条参考规则的覆盖判断)

## 未发布开发基线

直接替换源代码、API、SQLx 离线元数据和安装基线，内置规则重新写成提取和映射的定义，用源仓库语料验证。现有旧数据整批丢弃；开发环境的 PostgreSQL、Kafka、ClickHouse、Redis 在同一窗口切换新基线。Kafka 快照只属于新系统启动后的正常重试。清理执行边界及冒烟验收见[实施计划](plan.md#4-服务器开发数据重建)。
