# Ingest Rust 工程复审

按工作路径审查接入运行、规则预览、OCSF、归档和交付，并用 IAM 对照平台约定。实现记录见[计划](plan.md)。下文的目录调整、引擎生命周期及工作台验收是整改设计。

## 当前进展

代码已按职责模块组织，进程装配移到 `startup/`。本页分析当时的问题和取舍。当前实施见 [Ingest README](../../../src/apps/ingest/README.md)，后续验收见 [事件契约、存储与性能复审](contract-and-storage-review.md)。

## 模块边界

Cargo 规定库、可执行文件和测试的发现位置。Rust 命名惯例规定模块用 `snake_case`。应用其余布局由实际依赖决定。Qdrant 从可执行入口装配依赖，Vector 把输入、变换、输出和运行拓扑分开。SecPlexus 应和 IAM 对齐的是职责、接口和交付约定。Axum 的资源路由、Tokio 的任务管理和 SQLx 的事务则按 Rust 生态的类型和生命周期组织。[Cargo 布局](https://doc.rust-lang.org/cargo/guide/project-layout.html) · [Rust 命名](https://rust-lang.github.io/api-guidelines/naming.html) · [Qdrant 入口](https://github.com/qdrant/qdrant/blob/master/src/main.rs) · [Vector 架构](https://github.com/vectordotdev/vector/blob/master/docs/ARCHITECTURE.md)

IAM 的 resource handler 使用 [Go 公共结果](../../../src/packages/go/result/result.go)，[Store](../../../src/apps/iam/internal/repository/store.go) 用原生事务保持跨资源修改一致，权限来自自身目录。Ingest 按同一约定使用共享 Rust/Axum 结果适配、Ingest 自身的 SQLx 事务与 IAM 公共客户端。团队可以沿相同职责找到代码，底层任务调度和驱动类型按语言选用。

| 入口 | 归属及判定 |
| --- | --- |
| `main.rs`、`bootstrap/{receive,archive}.rs` | 两个运行角色确实各有依赖及退出顺序，集中装配能让入口保持清楚。建议用 `startup` 表达进程生命周期。改名随任务关闭边界的修正一起做，避免只移动文件。 |
| `service/` | 目前包含规则管理、协议监听、接收、OCSF、归档、审计和统计，属于几种不同的职责。优先让人从业务名直接定位。建议用 `parsing_rules` 持有脚本、试跑和内置规则，`inputs` 持有接入与协议配置，`events` 持有 OCSF 类型及归一化，`delivery` 持有接收、发布及归档确认。观测和审计投递各保留明确的调用者，拆分前画出依赖和可见范围。 |
| `api`、`repository` | 按资源找路由、授权、DTO 或 SQLx 操作。业务读模型归业务，PG 行类型归仓储。重复的边界转换有实质成本时再拆小文件。优先使用 `pub(crate)`、`pub(super)`，库的公共面仅暴露实际的外部调用入口。 |
| `kafka` | Ingest 的生产者、外部消费和归档消费共用的分区分配、主题身份和管理操作放在这里。发布、重放、确认及审计语义归各业务。Kafka 是连接与消息传输能力，HTTP middleware 继续由 Axum/Tower 管理。跨应用公共 crate 只承担连接和 TLS。 |
| 枚举和常量 | 业务权限和错误码来自所有者的权威目录，各语言分别生成导出。路由路径由所属资源模块持有，路由汇总处显示授权边界。私有超时、枚举和值保留在使用方。遇到两个真实消费者再确定提取范围。 |

## 权威定义与内置资源

`schema` 适合命名对外数据结构或协议文件。当前目录下还放了上游许可、生成器、VRL 脚本和测试输入，单一名称覆盖的职责过多。建议在 Ingest 应用下使用统一的 `resources/`，一级按内容用途划分，只有服务拥有的内容放在该应用。

- `resources/ocsf/` 保存固定版本的上游定义、许可、SecPlexus 事件约定、存储投影及可再生成的目录。生成命令与校验在 Ingest README 给出单一入口，导入定版、生成、API 可见版本和 ClickHouse 投影共同校验。
- `resources/parsing_rules/` 保存内置目录和随二进制分发的 VRL、随规则展示或用于初始化验收的样例。运行只装载已登记且经编译验收的条目。纯回归报文和预期结果归 `tests/fixtures/`。未来内置接入模板由 `inputs` 拥有，当前规则模板在业务入口根据协议提供。
- `resources/contracts/` 保存 Ingest 拥有的 Redis 键、Kafka 资源和接入协议定义。语言相关的绑定生成到各消费模块。平台通用响应等仍从 `src/packages/contracts/` 取得。DDL 保持在 `migrations/`，查表操作保持在对应仓储和查询目录。

改资源路径时同一提交核对 Rust 编译嵌入、生成工具、SQLx/Cargo、脚本、Compose、Web 消费和测试读取。随镜像内置的内容在构建或启动时验证，路由与接收共用同一版本快照。

## 实现审查与验证

| 优先级与位置 | 当前证据与影响 | 改法及验收 |
| --- | --- | --- |
| 高 · `service/inputs/receive.rs` | HTTP/Syslog 和 Kafka 各有一段缓存逻辑。锁外编译后写回导致冷启动短时并发重复编译。第 129 个键触发全清，影响其他版本的热请求。 | 共用以规则 UUID 和版本为键的有界缓存，区分编译预算与报文预算。评估 Moka 的同键并发初始化及容量淘汰。在同键突发、旧新版本交错和超过容量时核算编译次数、堆峰值、尾延迟和失败恢复。编译失败的下一次合法请求可以重新初始化。[Moka 缓存文档](https://docs.rs/moka/latest/moka/future/struct.Cache.html) |
| 高 · `service/sources/syslog.rs`、`service/sources.rs` | TCP 连接任务独立生成，父监听任务退出未等待所有连接任务。接入停用、重新配置或进程排空时存在数据和规则身份边界不清的问题。 | 用 Tokio 跟踪 TCP 子任务，先停接收，再在单一截止时间内等待已受理报文发布。用真实 TCP 长连接、发布阻塞、切换接入配置和进程信号检查退出时间、最后确认和拒绝后的行为。[Tokio JoinSet](https://docs.rs/tokio/latest/tokio/task/struct.JoinSet.html) |
| 高 · `service/sources/kafka.rs`、`service/archive.rs`、`repository/kafka.rs` | 外部消费与归档都读取分区分配代次，发布或写入的异步边界和提交之间仍需要真实重平衡测试。外部接入快照由分区位点写入并锁定分区头。 | 隔离 broker 复现任务在发布成功、提交之前遭遇分区撤销，检查原分配任务退出、接任消费者重放时的稳定事件 ID、提交位点、无已确认记录缺口。另验证同名主题重建、PG 快照锁竞争和归档写入部分成功。保留 ACK 后提交、按分区有序的协议边界。 |
| 中 · `api/events.rs`、`service/events.rs`、`bootstrap/receive.rs` | HTTP 目录使用静态 JSON，预览和接收还分别解码类型化数据。当前源是同一生成物，多处加载和字段访问使版本、错误处理、首请求成本分散。 | 启动加载一次，目录查询与标准化用同一个只读对象和各自所需的视图。回归固定版本及错误版本请求、不同类字段版本、预览与实收一致、坏目录导致启动失败。 |
| 中 · `service/observation/traffic.rs` | flush 先取出当前队列，某批 Redis 写入失败即返回。后续尚未尝试的批也会丢弃。读数属于尽力而为的统计，丢失边界需可诊断。 | 区分尚未发送、确定失败和确认状态未知。约束保留上限，避免 UDP 高负载下无界重试。隔离 Redis 注入某批失败，检查后续按策略送达、未知批不重复累计、恢复诊断和队列上界。 |
| 已修 · `spx-http` 的 Axum 适配 | 序列化返回错误时，外层状态覆盖框架错误，复现创建接口适配器返回 `201`。 | 成功编码后设置原状态，失败转为公共 `internal_error`，保留请求 ID 和 `no-store`。回归覆盖失败正文、HTTP 状态及私有诊断不外泄。[Axum 响应](https://docs.rs/axum/0.8.9/axum/response/index.html) |

### 配置、日志和持久化

当前 Cargo 锁定的主要版本为 Axum 0.8.9、Tokio 1.54.1、SQLx 0.9.1、redis-rs 1.8.3、rust-rdkafka 0.40.0、ClickHouse Rust 客户端 0.15.3、serde_yaml_ng 0.10.0 和 tracing-subscriber 0.3.23。保留当前依赖，用可观察的故障、契约和运行测试衡量需要更换或补充的部分。

- **配置**。当前 `spx-config` 使用 serde 和 YAML 解析库，先解析结构，再展开标量，防止环境变量改变结构。实际自维护部分是平台 `${VAR-default}` 语义。Go 支持更完整的 POSIX 表达式，Rust 对只支持的两种形式应有可执行的契约边界。现有共享样例还要覆盖嵌套表达式处理、Unicode、变量值含 YAML 字符、未设置和显式空值。顶层拒绝未知字段，子配置还要逐个核对。建议用已有依赖树中的 `serde_path_to_error` 取得安全字段路径，错误输出禁止包含实际值。仅当产品需要多来源覆盖时再评估通用配置框架。间隔单位按平台约定验证后再判断是否适合复用通用时长库。[Serde 字段路径](https://docs.rs/serde_path_to_error/0.1.20/serde_path_to_error/) · [config-rs 配置源](https://docs.rs/config/latest/config/)
- **日志**。Rust 用 tracing、subscriber 和文件轮转组件，Go 用 slog。SecPlexus 自维护的 JSON 格式保持顶层字段一致，当前 formatter 只写 event fields，需要测试 span-only 属性能否在请求和后台任务中找到。复用 tracing 的 span/事件与现成轮转。验证 UTC 时间、PID 1 退出前刷出日志、服务名、事件名、请求 ID、失败分类、脱敏、轮转和保留时间。字段契约可共享，writer 和日志上下文按语言使用原生实现。[tracing-subscriber 格式扩展点](https://docs.rs/tracing-subscriber/latest/tracing_subscriber/fmt/format/trait.FormatEvent.html)
- **PostgreSQL**。使用 SQLx 原生连接池、`Transaction` 与显式 `commit`。规则版本更新、绑定检查与审计出箱由 Ingest 的仓储按业务不变量组合。事务里持锁执行 SQL，IAM 投递在提交后独立处理。测试 PG 回滚、双并发绑定或删除冲突、事务外重试、接入删除后旧进程所见状态。以接入数、规则版本快照数、出箱积压量定义代表数据规模，记录查询计划和锁等待。[SQLx Transaction](https://docs.rs/sqlx/latest/sqlx/struct.Transaction.html) · [PostgreSQL EXPLAIN](https://www.postgresql.org/docs/current/sql-explain.html)
- **SQL 查找方式**。复杂或较长 SQL 按资源放在查询目录，保留 `query_file_as!` 等宏所需的静态路径以便编译检查。短查询与唯一关联仓储操作放一起，`query!` 一样检查入参和返回。多段强关联 SQL 可在同一仓储方法中按事务顺序阅读。单查询单文件是选择之一。用当期迁移后的隔离数据库更新并校验 `.sqlx`。ClickHouse 投影沿用 catalog 派生和 typed row，归档按批次确认。监控 PostgreSQL 按位点增长、ClickHouse 按接收速率增长、Kafka 滞留以及 Redis TTL 尺寸。连接和 TLS 用共享 crate，按受支持的部署角色验证真实握手。[SQLx 文件宏](https://docs.rs/sqlx/0.9.1/sqlx/macro.query_file_as.html)
- **结果协议**。管理 API 使用公共 `code`、`message`、`data`、`request_id` 和可选 `field_errors`。结果码由同一个 JSON 目录生成，Gin 和 Axum 各使用原生适配。Go 和 Rust 用同一份[响应样例](../../../src/packages/contracts/http-result.fixture.json)校验创建成功及字段校验错误。接口响应对照还需覆盖删除成功时的 204 缓存头、字段数值 0 与缺省的语义，以及编码失败日志。设备推送以各批次的接收和拒绝数量报告确认，与 IAM/控制台管理响应各自提供机器可读契约。
- **注释**。定向清点了 Ingest 的 48 个手写 Rust 源文件，并阅读了上述运行边界及共享实现。模块使用 `//!`，对外类型、字段和方法使用 `///`。特别说明脱敏、量纲、固定上限、所有权、重试和并发约束。对内部关键代码同样标注，包括 Kafka 分配代次、接入版本、存储令牌代次、VRL 样例次序的含义。每项整改对改动文件补足失败、关闭或依赖不变量。生成文件继续只由生成器更新。[Rust API 文档指南](https://rust-lang.github.io/api-guidelines/documentation.html)

## 仓库根与镜像

| 文件 | 维护位置 |
| --- | --- |
| Cargo、Go、pnpm 的 workspace 清单、锁文件和根工具链，`Makefile`、`.env.example`、`.dockerignore` | 根目录。负责整个 workspace 发现、统一开发入口和根构建上下文。 |
| `AGENTS.md`、`DESIGN.md`、README、LICENSE 与社区入口 | 根保留常用入口和发现约定。可把较长的治理说明收在 `docs/`，移动社区文件前检查 GitHub 发现规则和仓库链接。[GitHub 社区文件发现规则](https://docs.github.com/en/communities/setting-up-your-project-for-healthy-contributions/creating-a-default-community-health-file) |
| `sqlc.yaml` | 目前由根命令与 vet 脚本读取，实际查询属于 IAM。适合后续归 IAM，根命令用显式 `-f` 调用，同步相对路径和生成漂移校验。 |
| `.gitleaks.toml`、`osv-scanner.toml` | 已核对 Makefile 和 CI 使用显式路径，可以随仓库级扫描策略集中到 `config/security/`。迁移时同步参数和扫描覆盖验证。 |
| 本地 `.env`、`.idea/`、`.spx/`、`.desloppify/`、`bin/`、`logs/`、`certs/`、`node_modules/` | 已忽略的开发状态、凭据位置或生成物。切换开发输出路径前检查启动、证书及日志收集。 |

IAM、Console、Ingest、Web 各有模块 Dockerfile。根仍提供构建上下文，因为镜像构建引用共享 crate、Go 包、Web workspace 与锁文件。Compose 的迁移和初始化复用所属应用镜像。开发与外部依赖模式验证所有 Dockerfile 路径与镜像引用，再按目标平台做镜像构建和最小运行检查。[Compose build](https://docs.docker.com/reference/compose-file/build/) · [Docker 构建上下文](https://docs.docker.com/build/concepts/context/)

## 解析工作台

AiSOC 在实际浏览器查看列表和已保存规则。它把试跑放在结果旁，编辑多个样例时可以切换，运行结果独立呈现。腾讯云文档把脚本及执行预览放在同一工作区。阿里云文档允许使用已有日志或贴入样例，试跑后查看输出及诊断。采用这些操作位置与工作流证据，SecPlexus 继续用自己的模板、权限、单语言 VRL 和 OCSF 输出协议。[腾讯云日志服务](https://cloud.tencent.com/document/product/614/63940) · [阿里云日志服务](https://help.aliyun.com/zh/sls/data-processing-new-version-quick-start/)

当前源码有基础信息、样例、脚本和预览。同页同时展开五条样例会在窄正文把脚本和试跑推到下方。脚本底部的运行按钮与预览标题分离。改进设计是用模板的 Product Form 管理短字段，Invoice 并列结构管理编辑与结果，宽屏同屏输入和结果，窄屏保持纵向。一个当前样例编辑位，其余通过带编号及错误状态的列表切换。试跑放在输入到输出的显著连接位置，正文只保留一个入口。每次运行按本次草稿执行全批样例，默认预览当前样例，其他样例的失败位置可定位。改动后清楚呈现待试跑状态，旧响应不接管当前草稿。保存保留版本冲突和样例验证。

真实浏览器复现了第 50 条样例失败后页面虽翻到末页，焦点仍未落到失败报文的问题。旧实现在动画帧调用表单聚焦，当时目标页可能尚未挂载。已改为挂载完成后聚焦，回归覆盖跨页添加、删除和错误定位。Kafka 和 NDS 两条接入浏览器用例也已改用实际安装的 VRL 规则、样例及预览入口，继续检查协议实收、OCSF 字段、归档回查和独立复制。

## 验收清单

1. **常规构建**。Rust locked 测试、Clippy all targets、rustdoc、SQLx prepare check、目录生成和漂移检查。运行 Go 公共返回及 IAM 契约、Compose 两种模式、Web lint 和现有单元测试。
2. **真实组件**。隔离 PG、Redis、Kafka、ClickHouse 及 IAM 对照规则创建、改版本、绑定、授权拒绝、审计出箱失败重投、写库结果与释放锁。隔离数据规模下记录压测并发、输入字节量、磁盘增长、慢依赖和回查范围。
3. **交付正确性**。用真实协议完成 HTTP、Syslog 和外部 Kafka 接入，覆盖多日志类型与一条报文产出多事件。给 Kafka/归档路径分别注入重平衡和 ACK 间故障，验证稳定 ID、确认前后位点、最终 ClickHouse 查询和不误把作为失败的记录记为成功。超大报文要求明确拒绝或诊断，禁止无提示截断。
4. **浏览器**。真实会话走列表、查看内置规则、复制、新建、编辑、样例运行、诊断定位、保存后重开、单规则接入选择和只读访问。覆盖 1 条和 50 条样例、部分错误、来回切样例、运行中修改、晚响应、冲突重试。对桌面和窄正文分别检查中英文、浅深色、两侧导航和键盘可达性。确认输入、运行结果和保存入口在滚动时按流程有序可找。
5. **容器**。从模块 Dockerfile 建出镜像，检查 Linux 目标架构的版本和非 root、信号退出、配置路径、TLS、挂载权限及日志收集。单独验证普通与外部依赖模式的健康和迁移顺序，重复初始化并验证故障阻断。

静态扫描和正常链路通过各自提供证据。最终验收需要分别记录真实组件、故障、浏览器及镜像运行结果。

本轮实测通过 19 项 Rust 常规测试、5 项隔离真实组件测试、19 项 Ingest Playwright 用例、115 项 Web 单元测试和 13 项 Compose 校验。浏览器覆盖了设备实收、两套天眼模板、ClickHouse 回查、IAM 权限和审计、草稿失效和 50 条样例诊断。Go 共享响应与 IAM 客户端测试、Rust Clippy/rustdoc、SQLx 真实库 prepare check、目录和迁移边界检查也通过。Web lint 仍报告既有警告。四个 Linux ARM64 镜像完成构建和命令检查，新的 Ingest 镜像将同一隔离 PostgreSQL 库迁移两次。Kafka 重平衡、统计部分失败、连接排空和容量长稳仍需专项验证。
