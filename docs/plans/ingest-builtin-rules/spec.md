# 内置解析规则与数据接入模板

本页保留早期接入与解析产品的决策依据。当前规则工作台使用[单页 VRL 规则契约](../ingest-parser-model/spec.md)，服务架构与验收使用[Go 迁移计划](../ingest-go-migration/plan.md)。

此文档记录此前交付的模板。FortiGate 和 NGINX 内置内容已由迁移 00011 退役。当前内置目录见[Ingest 说明](../../../src/apps/ingest/README.md)。

内置 NGINX JSON Access 与 FortiGate Traffic and Admin Login，分别通过 Kafka 和 Syslog 接入。[实施与验收计划](plan.md)

## 首批候选与发布条件

管理员安装 SecPlexus 后，可以直接选用经过验证的解析规则，把设备日志归一化为 OCSF 事件。设备格式有差异时，可以查看原规则的每个设置，复制后在现有向导中修改，用自己的日志试算并保存。运维人员仍需明确创建数据接入，才能开始接收数据。

| 候选规则 | 支持的输入 | 输出事件 | 首批价值 |
|---|---|---|---|
| FortiGate 转发流量 | FortiOS 默认键值格式，type=traffic、subtype=forward | 网络活动，4001 | 还原源目端点、传输协议与策略放行或拒绝结果 |
| FortiGate 管理员登录 | 同一 Syslog 来源，event/system，日志编号 0100032001 或 0100032002 | 认证，3002 | 按登录结果、账号和来源追查设备管理访问 |
| NGINX JSON 访问日志 | 采用本项目公布的 JSON 日志格式，每条记录对应一次 HTTP 访问 | HTTP 活动，4002 | 按访问时间、来源 IP、请求方法、路径和响应状态追查请求 |

设备的两类日志共用一条 FortiGate 规则和一个 Syslog 接入。NGINX 使用独立的 Kafka 模板。两者都通过已有的新建向导配置。

## 用户怎么用

| 操作 | 产品行为 |
|---|---|
| 查找、查看规则 | 内置与自定义规则出现在同一列表，均可通过名称、厂商、产品、事件类型和来源查找。四步详情展示同一份定义的基础配置、字段提取、字段映射和验证结果。详情按当前规则重放已保存的样本；用户试算时，正文和敏感值沿用平台的脱敏展示。对允许处理的 JSON 文本，可以配置路径并查看允许展示的派生结果。 |
| 直接绑定 | 当前 Web 向导创建接入需要接入写权限，选择并试算规则还需规则读、写权限。模板沿用同一授权。接入详情、规则引用计数与自定义规则一致。 |
| 调整内置规则 | 详情提供「复制」。副本带入可编辑配置，用户填写新名称、用样本验证并保存后成为独立的自定义规则。原接入继续引用原 ID；要改用副本，由用户显式更换绑定。禁止通过 API 更新或删除内置原件。 |
| 从模板创建接入 | 在新建接入的第一步选择模板，也可直接手动创建。模板预填协议、产品身份及规则；名称、端口或 Kafka 连接由用户确认。接入试算使用表单中最终选定的厂商、产品和规则修订。手动修改来源身份后重新试算，预览与实际事件的产品信息应一致。 |
| 切换、取消或缺少权限 | 切换模板时清除不再适用的协议配置和先前的试算结果；不得无提示覆盖用户已填写的连接设置。取消不创建记录。按现有权限开放规则读取、试算和创建；缺少规则或权限时显示具体原因，保留手动创建入口。 |

**交付判据**：拿一条内置规则，在空白的新建向导中凭可见配置重新建一遍。对同一批样本，两者应提取相同字段，产生相同的业务字段、类型、枚举值和诊断。详情能够显示、复制能够保留但从空白页面无法配出的设置，也算未通过。

## 字段映射依据

NGINX 规则读取 JSON 格式的访问日志，原始字段映射保存在发布迁移（当期设计）。下表覆盖发布定义中的全部源字段，以及由平台补齐的公共字段。OCSF 目标以 1.10.0 为准。[原始变量定义](https://nginx.org/en/docs/http/ngx_http_core_module.html#variables) · [访问日志模块](https://nginx.org/en/docs/http/ngx_http_log_module.html) · [事件契约](../../../src/apps/ingest/schema/events/event-contract.json)

| 来源 | 标准字段 | 转换与证据 |
|---|---|---|
| `time`，来自 `$time_iso8601` | `time` | 表示写访问日志时的时间。读取源时区，转成 Unix 毫秒。规则声明了来源时间，缺失或格式错误会产生诊断，回退接收时间时标记 `time_source=received`。[NGINX 日志时间](https://nginx.org/en/docs/http/ngx_http_log_module.html#var_time_iso8601) · [OCSF Base Event](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/base_event.json) |
| `original_method`，来自 `$request` 的首个词 | `http_request.http_method`、`activity_id` | 原始请求行保留客户端方法。内部错误页可把 POST 改成 GET。标准方法按锁定版本的 40 个编码转换；合法扩展方法用 Other 并将原文写入 `activity_name`。冲突的显式活动编码在试算中报错。[错误页行为](https://nginx.org/en/docs/http/ngx_http_core_module.html#error_page) · [HTTP Request](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/http_request.json) · [HTTP Activity](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/network/http_activity.json) |
| `path`，来自 `$request_uri` | `http_request.url.path` | 取原始路径至首个字面问号，保留百分号编码。仅写入以斜杠开头的路径。[NGINX request_uri](https://nginx.org/en/docs/http/ngx_http_core_module.html#var_request_uri) · [OCSF URL](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/url.json) |
| `remote_addr` | `src_endpoint.ip` | 使用 NGINX 记录的客户端地址并验证 IPv4/IPv6。反向代理部署中的客户端地址取决于受信任代理配置。[NGINX Real IP](https://nginx.org/en/docs/http/ngx_http_realip_module.html) · [OCSF 网络端点](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/network_endpoint.json) |
| `user_agent` | `http_request.user_agent` | 保留客户端 User-Agent 文本。缺少此键时省略该映射。[NGINX 请求头变量](https://nginx.org/en/docs/http/ngx_http_core_module.html#var_http_) · [OCSF HTTP Request](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/http_request.json) |
| `response_code` 或 `nginx_status` | `http_response.code` 或 `status_code` | 前者是已发响应的整型状态码；后者保留来源产品的状态文本。采集示例只将已完成、写出数据且状态在 100–599 的请求作为响应记录。实测本地 444、499 无响应，上游实际返回的同码响应则正常记录。[NGINX 状态定义](https://github.com/nginx/nginx/blob/release-1.31.2/src/http/ngx_http_request.h) · [OCSF HTTP Response](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/http_response.json) · [OCSF status_code](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/dictionary.json) |
| `body_bytes_sent` | 不映射 | 采集值可以包含分块传输开销。实测正文 5 字节、日志 15 字节；OCSF `http_response.body_length` 表示实际正文长度。[NGINX 计数实现](https://github.com/nginx/nginx/blob/release-1.31.2/src/http/modules/ngx_http_log_module.c#L834-L847) · [OCSF HTTP Response](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/http_response.json) |

公共字段沿用同一条事件流水线。规则选择类 4002，平台据此生成类别 4，按类与活动编码计算 `type_uid`。访问日志没有安全严重度，使用 Unknown（0）。`metadata.uid` 标识平台事件，`metadata.version` 来自 OCSF 契约。已映射的产品身份优先，缺项由接入身份补齐。`metadata.spx` 记录接入、规则修订、接收时间和时间来源，供定位该条记录。[事件组装](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/pipeline/event.go) · [OCSF Metadata](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/objects/metadata.json)

### FortiGate 设备日志

源字段依据 FortiOS 键值日志，目标字段依据项目锁定的 OCSF 1.10.0。样本使用文档保留地址，独立构造。规则按类型与日志编号分类，未命中分支的记录进入既有的未分类诊断流程。[厂商字段说明](https://docs.fortinet.com/document/fortigate/7.6.0/fortios-log-message-reference/357866/log-message-fields) · [管理员登录成功样本](https://community.fortinet.com/fortigate-3/technical-tip-configuration-is-changed-in-the-admin-session-95562) · [失败样本](https://community.fortinet.com/fortigate-3/technical-tip-how-to-check-failed-admin-logins-from-the-gui-and-cli-176715)

| 来源 | 标准字段 | 含义 |
|---|---|---|
| 两类日志的 eventtime | time | 设备产生记录的 Unix 时间，按数字位数识别秒或纳秒，输出毫秒。 |
| srcip、dstip | src_endpoint.ip、dst_endpoint.ip | 流量的源目地址；登录时分别为客户端与设备管理地址。 |
| 转发流量的 srcport、dstport、proto | src_endpoint.port、dst_endpoint.port、connection_info.protocol_num | 原始端口和 IP 协议号。内外网方向缺乏依据，direction_id 取 Unknown。 |
| type=traffic、subtype=forward，action | activity_id、action_id | 活动取 Traffic。deny 对应 Denied；accept、close、start、timeout、client-rst、server-rst 表示策略放行。未收录动作保留映射诊断。[会话动作定义](https://docs.fortinet.com/document/fortigate/7.0.0/fortios-log-message-reference/13/13-log-id-traffic-end-forward) |
| 管理日志的 logid | activity_id、status_id | 仅对管理员登录取 Logon。0100032001 对应 Success，0100032002 对应 Failure。日志编号用于识别消息种类，不用作事件实例 ID。 |
| 登录日志的 user、msg | user.name、message | 设备报告的登录账号和原始说明。 |

OCSF 对照见[网络活动](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/network/network_activity.json)和[认证](https://github.com/ocsf/ocsf-schema/blob/2d209039d9c476ab76e83fb58b6f99374d40a994/events/iam/authentication.json)。两类记录均由平台生成事件唯一标识。设备的 Syslog 日志级别不参与安全严重度映射。

## 接入模板的边界

**FortiGate 经 Syslog 发送。** 设备启用相应策略的流量日志及系统事件日志，选择默认键值输出格式。向导预选规则和协议，管理员指定可达的监听端口并用设备日志正文试算。生产端的设备、转发器和防火墙须允许所选传输。本规则覆盖转发流量和管理员远程登录；VPN、UTM、本机流量以及其他系统事件不在覆盖范围。

**NGINX 经 Filebeat 投递 Kafka。** 用户提供外部来源集群的 brokers、topic、消费起点及需要的凭据引用。配置示例要指定 Kafka 消息 value 的形状，确保样本框所贴内容与消费者实际收到的消息一致；Filebeat 的采集元数据不能改变既定字段路径。首次试算读取样本，只有用户最终提交创建后才按现有机制启用接入。示例要求 Filebeat 能写入指定的来源主题，Ingest 能从自己的运行网络读取同一主题。整栈 Compose 自带的 Kafka 只通告容器网络地址，模板不预填该地址或平台内部事件主题。[NGINX 日志格式](https://nginx.org/en/docs/http/ngx_http_log_module.html#log_format) · [Filebeat 文件采集](https://www.elastic.co/docs/reference/beats/filebeat/filebeat-input-filestream) · [Kafka 输出](https://www.elastic.co/docs/reference/beats/filebeat/kafka-output)

## 存储与内容维护

1. 内置和自定义共用 PostgreSQL 的 `ingest.parsing_rules` 及 `ingest.inputs.parsing_rule_id`。业务来源仅由已有的 `builtin` 表示。规则执行使用同一份持久化定义、同一解析器和同一事件写入链路。普通创建接口仅能创建自定义规则。
2. 内置内容由 Ingest 按版本随应用交付，每条规则有稳定 ID；名称可更新。交付前用普通规则的编译、约束校验和样本试算生成验证摘要；安装时写入经过验证的定义及对应摘要。部署流程具有写内置原件的权限，业务接口继续只读保护。更新递增当前版本号，用户副本与原件各自维护。发布说明列出新增或更名的内置名称；升级前可检查同名自定义规则，按原 ID 更名后仍保留已有接入绑定。
3. 模板只描述新建向导的初值和可选规则引用。模板没有运行状态，不需要模板实例表。用户提交后，系统只保存一条普通数据接入，后续编辑、停用、删除及审计沿用原有能力。
4. 公开可分发的脱敏样本与内容定义由 Ingest 维护；用户试算样本按现有流程交给 Ingest 校验；保存内置或自定义规则时，当前规则保存有序样本列表和验证摘要。只试算的样本不会入库。设备覆盖范围以测试过的报文形态为准。来源记录包含上游版本、文件、许可证、借鉴范围，以及可验证的预期字段。

## 发布验收标准

每条发布的规则须能从空白向导重建，并取得实际收包到 ClickHouse 的比对证据；每个发布的模板须通过正常入口创建接入。两条规则、两个接入模板，共覆盖三类日志。失败样本、权限、重复安装、内容升级及自定义副本隔离按[验收矩阵](plan.md#验收矩阵)逐项记录。公开样本兼容性与厂商真机认证分别标注。
