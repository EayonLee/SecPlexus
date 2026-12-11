# 内置解析规则与数据接入模板实施计划

本页保留早期接入与解析产品的决策依据。当前规则工作台使用[单页 VRL 规则契约](../ingest-parser-model/spec.md)，服务架构与验收使用[Go 迁移计划](../ingest-go-migration/plan.md)。

本文中的提交链接指向当时审查的实现。当前 Ingest 的可执行入口及数据契约见[模块说明](../../../src/apps/ingest/README.md)。

此文档记录此前交付的模板。FortiGate 和 NGINX 内置内容已由迁移 00011 退役。当前内置目录见[Ingest 说明](../../../src/apps/ingest/README.md)。

当前范围为 NGINX 访问日志及 FortiGate 的转发流量和管理员登录。[字段依据](spec.md#字段映射依据)

## 本次交付与实测

| 环节 | 独立核对结果 |
|---|---|
| NGINX 采集 | 1.31.2 实际请求验证了三个边界。5 字节分块正文的发送计数为 15；POST 经内部错误页转 GET，日志仍记录原始 POST；本地 444、499 关闭连接无响应，上游返回相同状态时客户端可以收到响应。上述结果来自退役前的采集回归。 |
| 平台归一化 | 独立断言 OCSF 1.10.0 的全部 40 个标准 HTTP 方法；扩展方法保留原名，显式活动映射与请求方法冲突会产生字段诊断。测试覆盖内嵌 JSON 的可选缺键、严格缺键、类型错误、损坏正文及整数标识精度。 |
| 安装与实收 | 隔离 PostgreSQL 验证安装、重复及并发迁移、同名冲突回滚、内置只读；Kafka 重试沿用原修订。通过浏览器模板创建接入，向来源 Kafka 写入 MKCOL 日志，回读平台事件并逐字段对比 ClickHouse 正文，核实活动编码 22。 |
| FortiGate 实收 | 浏览器从 Syslog 模板创建接入；向同一端口发送两条 TCP RFC 5424 报文（放行流量、失败登录）和一条带 PRI 的 UDP 拒绝流量。按接入 ID 读取三条 Kafka 事件，逐条比对 ClickHouse 正文。使用公开格式构造样本，未连接厂商真机。 |
| 设备证据 | FortiOS 消息手册和厂商示例给出流量方向、策略动作和管理员登录编号。按两个分支回放四条自编样本，并用其他子类型验证未命中行为。 |

原始发布定义（当期设计） · 发布样本迁移（当期设计） · 退役迁移（当期设计）

## 一、从现有代码接入

| 已核对的事实 | 设计决定 |
|---|---|
| 当前列表查询已有来源筛选。普通创建由数据库生成 ID，更新和删除 SQL 排除内置记录。 | 保留同一张表、同一套管理接口。由现有 Goose SQL 迁移按稳定 ID 写入。逐一验证修改和删除的 API 权限边界。[规则 SQL](../../../src/apps/ingest/internal/repository/queries/parsing_rules.sql) |
| 普通保存先编译定义，再按样本和分支覆盖生成验证摘要；新建、详情、编辑及复制已有共用入口。 | 复用编译与样本验证函数；保留现有管理入口和四步向导。规则来源不参与选择解析引擎。[保存与验证](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/service/parsing_rule.go) · [Web 入口](../../../src/apps/web/src/spx/pages/parsing-rules.tsx) |
| Syslog 通道识别信封后提交拆出的字段，非 CEF 规则读取其中的 message；未识别的信封沿原文本路径提交。 | 分开留存“线上发送的字节”和“规则收到的正文”的脱敏测试样例。试算与真收都通过，才能列为支持的信封形态。[通道](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/input/channel/syslogchannel/channel.go) · [解析路径](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/pipeline/mixed.go) |
| 接入向导已有协议配置、规则选择、试算和最终创建流程；Kafka 凭据以部署凭据名引用。 | 模板复用这些表单字段和提交接口。接入试算应使用表单实际来源身份，连接可达性单独验收。模板和示例均不包含私有地址、密钥或预占端口。[接入模型](../../../src/apps/ingest/internal/model/input.go) · [接入向导](../../../src/apps/web/src/spx/pages/ingest-input-wizard.tsx) |

## 二、实施前审查与处理要求

| 环节 | 复核结果与处理 |
|---|---|
| 四步详情 | 设备规则的键值分隔符、分类条件、映射、常量、枚举值表与时间单位均须能在普通向导查看和配置。 |
| 样本与收包 | 使用实际接入身份试算消息正文。Syslog 接入识别信封并解析正文，再通过 Kafka 和 ClickHouse 核对来源及事件内容。 |
| 权限 | 接入写权限用于创建，选择规则还需规则读权限，试算路由要求规则写权限。模板继承相同边界。若今后要求接入人员独立验证，应评审只允许按已保存规则 ID、版本试算的授权，不开放提交任意定义的写接口。[规则路由](../../../src/apps/ingest/internal/router/parsing_rules.go) · [接入路由](../../../src/apps/ingest/internal/router/inputs.go) |
| 标准语义 | 依据锁定版本的 OCSF 目录验证端点角色、协议号、设备策略动作、管理员登录结果和设备时间；设备消息编号只参与分类及结果映射。 |

设备样本为自编脱敏记录，分别验证分类、字段和时间单位。

## 三、实施顺序

### 1. 锁定报文、字段和可表达性

- 为两条规则分别建立对照表，逐字段记录来源键、原始类型与单位、OCSF 目标路径、枚举依据、缺值行为、是否可在现有向导配置。由审核者按来源材料写出独立预期字段和值（含类型和应缺失的字段）。试算的 ok 只说明解析成功；字段错位也可能得到合法事件，不能用解析器自身输出生成期望值。固定参考版本，区分项目自编样本、上游公开样本和脱敏真机样本。
- FortiGate 使用普通 KV 解析、设备时间和两个分类分支。对照秒与纳秒时间、端口、放行与拒绝、成功与失败登录，并输入本地流量、注销及 VPN 报文检查分类边界。
- NGINX 自编 JSON 日志设置，用 `log_format … escape=json`、带时区时间、访问方法、路径、来源 IP 和响应状态建立字段清单；从 `$request_uri` 提取首个字面问号之前的原始路径；`$uri` 已规范化且可能随内部跳转变化。用带查询串、百分号编码和内部重写的实际请求核对落库路径，同时确认数字、引号及缺值。[NGINX 请求变量](https://nginx.org/en/docs/http/ngx_http_core_module.html#var_request_uri)
- 用 Filebeat 的 `filestream` 读取每行原文，Kafka output 的 format codec 显式发送 `%{[message]}`，以一个请求对应一个 JSON 消息。固定示例使用的 Filebeat 版本与稳定的 filestream ID。用小于 1 KiB 的新文件测首条投递；若该版本等待文件达到指纹长度，再用真实访问追加到超过阈值，记录小文件提前轮转时的限制。回读来源主题核对原始 JSON。不同版本对小文件的默认行为有差异。[Filebeat 文件指纹](https://www.elastic.co/docs/reference/beats/filebeat/filebeat-input-filestream#filebeat-input-filestream-file-identity)
- 逐条从普通新建向导创建并记录脱敏的 API 定义及独立预期结果。先验收 NGINX 单行 JSON；FortiGate 分别验证两类日志。需要改变通用语义时，先用失败用例明确边界，再同步引擎、Web 配置和验证。
- 按候选出具结论：可交付、需通用改造，或来源证据不足。仅发布通过者及对应模板选项；受阻能力、未映射字段与真实影响分别列明。

### 2. 随部署交付规则

- 规则清单、稳定 ID 和脱敏样本按 Ingest 的解析规则业务维护，独立预期输出放测试数据目录。`schema/events/` 仍是事件契约权威来源，厂商内容作为其使用方。[模块目录约定](../../development/backend-structure.md)
- 采用 Ingest 现有 Goose SQL 迁移路径。交付前用普通规则编译与样本试算生成批准版本的 SQL 数据迁移，包含真实验证时间、定义指纹、覆盖分支及通过数。SQL 为不可变发布产物，禁止再手写一份定义。发布检查重放样本并核对独立预期字段。执行指纹排除了描述和分支显示名，故另从迁移后的数据库比对原件名称、厂商、产品以及含描述、分支名在内的完整规范化定义；JSON 对象按语义比较。重验时不要求重现发布时钟。部署只执行已审核的 SQL。避免在未来新装时让新版引擎执行早期业务验证，也无需在迁移、只读版本检查两处另行注册 Go 迁移。[迁移与就绪版本检查](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/repository/database.go) · [验证摘要](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/service/parsing_rule.go)
- 安装按批准的稳定 ID 插入。升级按 ID、内置来源及预期原件版本更新并核对影响行数。同名自定义、ID 冲突、原件版本异常导致该次迁移回滚；禁止覆盖。升级说明列出本次内置名称，按数据库的 `lower(btrim(name))` 比较。遇到同名自定义时，在升级前通过原版本的规则编辑入口给自定义规则更名，再执行迁移，核对其原 ID 和所有接入绑定。ID 或原件版本冲突须单独诊断，更名无法解决。重跑与并发复用既有迁移锁和版本台账。样本或预期字段不匹配在发布前拦截，数据库状态冲突在安装时拦截，分别测试两种失败。

- 更新原件后，Syslog 每帧从内存注册表取当前接入配置，同端口的长连接可跨过刷新点。Kafka 按接入、主题身份、分区和位移保存执行边界；每个配置切换边界保存执行定义。已准备的位移按该定义重试，新版本在已确认的下一段位移生效。用户副本保持独立。[Syslog 收包](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/input/channel/syslogchannel/channel.go) · [Kafka 执行边界](../../../src/apps/ingest/internal/repository/kafka_execution.go)
- 本批安装一个原件、每次内容更新递增版本号；安装不扫描事件表，不必读取 Kafka 或 ClickHouse。实时报文沿已有接入快照使用已编译规则，禁止每条消息查询内容目录、下载上游规则或重新编译正则。

### 3. 打通模板、详情与复制

- 接入模板仅服务 Web 向导。由 Web 维护模板标识、预填协议及引用的公开规则 ID，复用现有按 ID 查询及规则选择回调获取名称、厂商、产品、版本。普通创建接口负责验证绑定。验收检查每个引用都指向已安装的预期原件；同名自定义不能顶替。首批无需新管理端点、数据表或运行态模板服务。[现有规则查询](../../../src/apps/ingest/internal/repository/queries/parsing_rules.sql) · [接入向导](../../../src/apps/web/src/spx/pages/ingest-input-wizard.tsx)
- 在新建接入第一步选模板；当前仅 NGINX 可选，预填 Kafka。保留用户已编辑的来源身份和连接设置，明确处理切换协议后不适用的值。规则查询失败可重试，缺失时提示不可用，手动创建独立可用。字段反馈、键盘和窄屏通过既有向导验收。

- 规则详情和副本沿用现有页面。检查正则、派生字段顺序、JSON 路径、时间格式、值映射和默认值都能正确往返。提供可公开复制的样本作为接入文档示例，用于用户试算；已保存的日志样本随当前规则按顺序保存，复制时带入。原件与副本共用四步组件和按当前版本重放的只读接口。接入创建、查看和编辑共用步骤，运行诊断仅在查看时提供。配置修改后必须重新验证。
- 账号有写权限时可复制并提交自定义规则；只读账号仅可执行现有获授权的读取动作。模板创建使用当时有效的规则和正常权限；并发更新或删除自定义规则引用时返回现有冲突反馈，不能悄悄绑定别的规则。取消向导、打开详情和选择模板均不得启动监听或消费。

### 4. 实测、文档和交付

复用团队开发依赖并隔离测试资源。通过真实管理入口新建接入，用独占测试端口或 topic 发送消息，同时检查输入观察结果、内部 Kafka 事件及 ClickHouse 落库。测试后仅清理本次拥有的资源。安装及升级场景用独立的 PostgreSQL 环境验证，并覆盖源码与 Compose 两条正式部署路径。[项目测试分层](../../development/testing.md)

**比对预览与存储。** 页面试算会隐藏 `message`、整段 JSON 和部分长值；预览事件超出预算还会省略字段。展示层核对允许显示的值和脱敏效果。业务字段完整性用独立预期对照内部 Kafka 事件，再取该事件的 `metadata.uid`，按输出 `time` 选择 UTC 查询窗口（左闭右开、最多 31 天），通过已授权的事件读取接口回查 ClickHouse。公开历史样本按其事件时间查询；不要使用试算生成的事件 ID 或今天的时间窗口。这样可以区分展示脱敏、查询窗口错误和实际丢字段。[事件查询](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/handler/event.go) · [预览处理](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/parsingrule/normalizer/branches.go)

## 验收矩阵

| 场景 | 操作与通过条件 |
|---|---|
| 安装、并发与冲突 | 空库安装、原库重跑、两个迁移进程并发、预先存在同名自定义、发布检查使用无效样本，迁移事务内制造冲突。逐一检查原件数量、ID、来源、修订、迁移状态及事务回滚；同名自定义按升级说明更名后重跑，核对原接入仍引用自定义规则，安装不创建任何接入。 |
| 内容升级 | 保存一个用户副本并分别绑定原件、副本。安装新内容后原件版本递增，原绑定仍在，副本的定义和修订不变；既有 Syslog TCP 连接在注册表刷新后继续发送，检查新事件的解析规则版本。Kafka 在同一测试分区重试一段已准备、未提交的位移，核对原修订、来源记录 ID 和事件 ID；在已确认的新边界发送下一条，再核对新修订。 |
| 规则同构 | 每条原件做“查看四步 → 复制 → 改名验证保存”，另从空白重建。对齐显示名称和等价分支标识后，比较三者的执行配置与业务输出；只剔除规则 ID、事件 ID、接收时刻、验证时刻等本次执行生成的元数据，业务时间按固定测试时钟或相同输入核对。 |
| 管理与权限 | 验证来源和事件类型筛选、绑定、引用数、复制后修改，以及直接请求修改或删除原件均遭拒；尝试从普通创建接口指定内置来源不得生成内置记录。 |
| 已发布接入模板 | 对比相同配置下手动创建与模板创建的请求与落库记录；验证手动修改、切换、取消、重名、端口冲突、失效凭据引用、缺权限以及试算失败不能继续。用户覆盖模板厂商或产品后，旧试算失效；分别核对新建、编辑时的预览和落库产品信息，也验证接入产品留空的既有回退。Kafka 用独立新接入分别验收两个起点。在创建前后各写一条具有已知 Kafka 记录时间戳的消息，正文可带同一历史访问时间；从最早位置应读到两条仍保留的消息，从创建时间开始应只读到后一条。已有消费组重启从已提交位移续读。[消费者配置](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/input/channel/kafkachannel/consumer.go) |
| 设备实收 | 通过 FortiGate 模板创建一个 Syslog 接入，重放转发流量与失败登录，按输入身份回读 Kafka，在 ClickHouse 比对原始事件。 |
| NGINX 实收 | 先准备独占的来源主题，从 Filebeat 和 Ingest 各自的运行网络验证 broker 通告地址、写入和消费权限。默认 Compose 仅通告 `kafka:9092`，未对宿主机发布，外部采集示例填写实际来源集群地址。[Compose](../../../deploy/compose/compose.yaml) 再由 NGINX 产生成功访问和错误响应，经 Filebeat 写入该主题。回读 value、用同一内容做页面试算、核对落库事件 4002 的方法、状态、路径、IP 和时间。断言 GET 对应活动编码 3，扩展方法保留 Other 与原名，不能被默认 Unknown 遮盖。另测 IPv6、缺可选字段和非法状态码。 |
| 重试与资源边界 | Kafka 回放相同来源记录，按平台现有身份和位移承诺核对结果；不声称网络投递“恰好一次”。用接近现有大小限制的合法和超限报文检查既有拒绝、诊断及性能边界；日志仅记规则 ID、接入 ID、阶段与受控原因。 |
| 操作说明 | Ingest README 说明支持的日志种类、配置示例、混发限制、故障诊断和内容升级。Web README 记录模板使用的现有页面与组件。公开实测结果区分合成数据、公开样本回放和真机验证范围。 |

每条规则的验收记录保留脱敏输入、期望业务字段、真实预览与落库差异、实际组件版本和失败用例结果。实现阶段按[测试要求](../../development/testing.md)执行有关的 Go 单元与集成、Web 检查和浏览器关键流程。索引按实际通过数量注明交付状态及受阻项；全数通过时才标注全部完成。

## 参考实现与复用范围

| 来源 | 借鉴内容 |
|---|---|
| [Flocks 深信服 SIP 处理](https://github.com/AgentFlocks/flocks/blob/c52c1cda9cb82432121a12040e4c8cbef9a39ff5/flocks/ingest/syslog/sangfor.py) · [报文测试](https://github.com/AgentFlocks/flocks/blob/c52c1cda9cb82432121a12040e4c8cbef9a39ff5/tests/ingest/test_syslog_parser.py) · [许可证](https://github.com/AgentFlocks/flocks/blob/c52c1cda9cb82432121a12040e4c8cbef9a39ff5/LICENSE.txt) | 核对变体、报文边界与字段冲突。在 SecPlexus 自编脱敏样本和声明式规则。直接复用上游材料时按其许可证保留相应声明。 |
| [w3a_SOC 的 NGINX 配置](https://github.com/smarttang/w3a_SOC/blob/ba3e5fb8af31373e595191a2179d42e8a9baa3ff/deploy/docker-compose-x86_64/nginx.conf) · [Filebeat 配置](https://github.com/smarttang/w3a_SOC/blob/ba3e5fb8af31373e595191a2179d42e8a9baa3ff/deploy/docker-compose-x86_64/filebeat-nginx.yml) | 参考国内 SOC 的采集部署形态。该版本根 LICENSE 为空；项目独立编写、测试和维护配置，不复制其文件。 |
| [NGINX 日志模块](https://nginx.org/en/docs/http/ngx_http_log_module.html#log_format) · [Filebeat filestream](https://www.elastic.co/docs/reference/beats/filebeat/filebeat-input-filestream) · [Kafka output](https://www.elastic.co/docs/reference/beats/filebeat/kafka-output) · [OCSF 1.10.0](https://github.com/ocsf/ocsf-schema/tree/2d209039d9c476ab76e83fb58b6f99374d40a994) | 用官方文档确定日志转义、采集和输出编码，以锁定版本的 OCSF 与本地目录确定字段语义，最终以真实消息和事件回读验收。 |
