# 基础设施连接实施计划

本文中的提交链接指向当时审查的实现。当前 Ingest 的可执行入口及数据契约见[模块说明](../../../src/apps/ingest/README.md)。

已实施，已完成隔离部署和开发服务器实际连接验收。当前配置见[根模板](../../../.env.example)，部署命令见[配置指南](../../development/configuration.md)。

## 一、改造前的基线

| 范围 | 改造前已复现的行为 | 实施影响 |
|---|---|---|
| PostgreSQL | [共享连接代码](../../../src/packages/go/postgresql/config.go)优先返回现有 URL，分项生成的连接串固定带 `sslmode=disable`。IAM 与 Ingest 各有一份 YAML 映射。 | 单改根文件会使 TLS 选项无效，残留 URL 还会覆盖新的主机和凭据。两个模块与共享包须同批修改。 |
| Redis | [连接配置](../../../src/packages/go/redis/config.go)优先用 URL，分项固定使用 `redis`。两个模块在加载时回填 URL，[建连](../../../src/packages/go/redis/open.go)再解析一遍。 | 从有效旧连接提取 ACL 用户和逻辑库；直接采用模板默认账号可能导致远程认证失败。 |
| Kafka | [模块 YAML](../../../src/apps/ingest/config.yaml)当前 broker 默认留空，[配置加载器](../../../src/apps/ingest/internal/config/config.go)派生两个主题和消费组。[资源检查](https://github.com/EayonLee/SecPlexus/blob/3dda08d08ffb4430371e100201610a6c8b58c231/src/apps/ingest/internal/connection/kafka/preflight.go)校验已有主题的保留策略。 | 根模板与 YAML 都需改为本机 broker 默认值。切换连接时保留当前协议、认证、命名空间及留存设置，避免换到新的主题或消费组。 |
| ClickHouse | [校验与启动](../../../src/apps/ingest/internal/config/config.go)读 URL 及旧库名键。写入和迁移需要有效 URL；[查询客户端](../../../src/apps/ingest/internal/bootstrap/serve.go)仅在 URL 非空时创建。用新 HOST、PORT、TLS、DATABASE 单独执行 `check-store-config` 已复现退出码 1。 | 迁移、权限检查、写入、详情查询必须共用生效库名和 HTTP(S) 端点。替换“URL 非空才启用回查”的旧判断。 |
| 容器 | 用测试域名与非默认端口渲染 [Compose](../../../deploy/compose/compose.yaml)，Ingest 仍连接 `postgresql:5432`、`redis:6379`、`kafka:9092`、`http://clickhouse:8123`。设置 PG、Redis 的 PORT 只改变了宿主机发布端口。Kafka 通告容器内地址；Kafka、ClickHouse 均未发布宿主机端口。 | 默认整栈服务发现是预期行为。外接覆盖须同时调整环境、初始化、依赖等待与启动集合。基础设施容器自己的探针继续检查其本身。 |
| 启动与交付 | [源码启动](../../../scripts/start.mjs)迁移 PG，随后启动四个应用。[事件维护入口](../../../scripts/event-store.mjs)另行执行主题初始化、事件表迁移和写入。[Compose 脚本](../../../scripts/compose.mjs)固定传入基础文件的 `-f`。 | 文档给出能实际运行的完整链路。外接 Compose 明确用原生双 `-f` 命令。Go 镜像在构建时复制 YAML，更新 YAML 后重新构建应用镜像。 |
| 测试与工具 | [Compose 回归](../../../tests/integration/compose.test.mjs)中三项基线检查通过，覆盖自带服务发现、启动依赖和凭据覆盖。[浏览器运行器](../../../src/apps/web/tests/e2e/run.mjs)向被测服务注入旧运行时 URL，只向写入端单独设置测试 ClickHouse 地址；[浏览器断言](../../../src/apps/web/tests/e2e/ingest.spec.ts)直接查询 `secplexus.events`。 | 测试必须保证应用、写入端和断言访问同一隔离库；使用自定义库名证明一致性。离线校验通过不能证明 TLS、账号或事件查询实际可用。 |

## 二、实施顺序

### 1. 配置加载与客户端

- [x] 先为现有缺口增加失败测试。调整根模板、[IAM YAML](../../../src/apps/iam/config.yaml)、[Ingest YAML](../../../src/apps/ingest/config.yaml)及对应配置结构。保持“进程环境优先于根文件、缺省取模块 YAML 默认值”的规则。主机、端口、库名、broker 等必需项显式置空时报告配置项；密码空值遵循目标组件的认证方式。默认值只在 YAML 定义一次，同步测试根模板，避免在 Go 和脚本再建一套默认表。
- [x] PG 在共享包中按字段安全构造连接，沿用 pgx 支持的标准 SSL 模式；用 `verify-full` 验证可信证书与主机名。Redis 从分项构造 go-redis 连接选项，带上 ACL 用户、密码、逻辑库和 TLS。保留现有连接池、超时、就绪探测及错误脱敏。PG、Redis 的迁移和常驻进程均走所属模块的同一加载路径。
- [x] Ingest 的 ClickHouse 分项传到现有 HTTP 客户端，统一构造 HTTP(S) 端点，IPv6 正确加方括号，凭据继续通过认证头传递。保留数据库标识符校验、连接复用、写入时限和现有结构检查。分别走通 `migrate-event-store`、`check-event-store`、`store-events` 和 `serve` 的事件查询；核对外部账号具有现有建库/建表、读写和检查所需权限。
- [x] Kafka 保留多 broker、已有四种安全协议、SASL 机制和 CA 配置；验证域名加端口和多地址输入。平台 Kafka 配置只传给主题管理、发布、消费端。保留 `input.kafka.credentials` 的数据源专属认证。首次建主题应用七天默认值；已有主题先调整 broker 的 `retention.ms`，再重启并回读。
- [x] 复核[根环境过滤](../../../scripts/environment.mjs)、各模块配置校验与维护命令。IAM 获得 PG/Redis，Ingest 获得其依赖，Web 和 Console 不接收四组连接凭据。必要时修正过滤或文档；无需为这两个模块新增存储配置。源码启动保持服务与事件写入进程的既有分工。

### 2. Compose 和现有环境切换

- [x] **自带整栈。** 基础文件内部固定按服务名和容器端口连接；根文件的回环地址用于宿主机进程。将 PG、Redis 宿主机发布端口从远程客户端 PORT 语义中解耦，保留默认回环发布；已有非默认发布端口在部署覆盖文件显式保留。根模板不增加第二组端口。保持内置 Kafka 配对的 SASL/PLAIN 监听和客户端设置。ClickHouse 镜像初始化与应用统一使用新库名键。
- [x] **容器外接。** 交付一个精简、可执行的外接覆盖示例，仅维护与基础编排的差异。采用 Compose 原生多文件合并；文档列出从根目录执行的完整 `config` 和 `up` 命令（包括项目目录、根 env 文件、基础及覆盖文件和所启动的服务）。从首次空环境启动时验证镜像构建归属。外接实例不随应用启动；移除对这些本地容器的 `service_healthy` 等待，保留 IAM 初始化、Ingest PG 迁移、主题初始化、ClickHouse 迁移及业务依赖顺序。明确 Compose 版本要求并在实际版本上验证。[Compose 合并规则](https://docs.docker.com/compose/how-tos/multiple-compose-files/merge/)
- [x] **地址及证书一致。** PG 的迁移、首次管理员初始化与常驻服务共用实际 PG 目标；Kafka 初始化、Ingest 发布、事件写入端共用平台集群；ClickHouse 迁移、写入和回查共用实际库。应用的探针检查所用依赖，私有 CA 在容器内以只读方式可用。属于 Kafka 的证书路径按容器内路径传入。源码运行所需的独立 Kafka 应向宿主机通告可达地址；配置指南明确默认整栈中的 Kafka/ClickHouse 没有宿主机入口。
- [x] **整理私有环境。** 在移除旧键前，按实际生效的 URL 或分项核对主机、端口、库、ACL 用户、密码和 TLS；保留外部 Kafka 的协议及本机测试设置。特殊字符按 URI 语义解码一次，按 dotenv 规则写回；发现额外连接参数、代理子路径或证书选项时逐项确认等价配置。无法等价表达的先报告，不能静默丢弃。同步键名、分组与注释，私有值不进 Git、日志或计划。仅运行配置和脚本做一次性切换，不引入双读或自动数据迁移。

**开发环境。** 开发服务器提供持久化的 PostgreSQL、Redis、Kafka 和 ClickHouse。首次验收时，Ingest 的旧迁移版本 15 高于源码基线 1，迁移保护按预期拒绝启动。经授权清空开发数据后，已用原 `.env` 和当前源码验证重建与启动。遇到其他环境的版本冲突时，按 [Ingest 恢复说明](../../../src/apps/ingest/README.md) 处理。

### 3. 测试、命令和文档

- [x] 更新脚本、模块 Go 测试、Compose 与 Web E2E 中传给**被测服务**的旧键。专用测试资源变量 `SPX_TEST_*`、sqlc/goose 需要的 DSN 仍归测试工具；只在启动被测进程的边界转换，数据库、Redis 库号、凭据和 TLS 必须保真。任何测试都不能因缺少测试连接回落到用户的开发库。
- [x] 补齐维护入口：`make config` 离线校验模块；`make dev` 或 `make preview` 使用源码配置；独立进程用 `make event-store ACTION=...` 顺序初始化主题、迁移与检查 ClickHouse、启动事件写入。默认 Compose 自行完成相应作业。记录目标库版本不匹配、证书不可信、Kafka 元数据地址不可达、消费者积压等排查入口。遇到不兼容的开发库保留原数据，按模块现有恢复流程处理。
- [x] 更新[配置指南](../../development/configuration.md)、[部署架构](../../design/architecture/03-deployment-architecture.md)、[测试指南](../../development/testing.md)、中英文根 README、IAM/Ingest README、共享包说明。核对 Web README 中的 E2E 说明和 Console 的服务依赖边界。根模板负责展示操作项，部署指南维护自带、外接、TLS 及重启生效步骤；模块 README 用链接复用。同步注释、命令帮助、CI 和测试夹具中的有效引用；历史计划保留当时的决策。

## 三、验收记录

| 项目 | 实测结果 |
|---|---|
| 根文件与模块配置 | 屏蔽私有值后，两个根文件的 95 个公开键、先后顺序、注释和空行一致，重复键为零。回归用例逐项比对三个 Go 模块及 Web 的模板默认值，也检查无读取方的公开键。Web 的动态 Origin 和测试专用设置按各自入口核对。 |
| 应用容器外接 | 仅启动应用和初始化任务，使用既有 PG、Redis、Kafka 和新部署的 ClickHouse。非默认端口、自定义数据库和 Kafka 命名空间均生效。冷启动、重启后均从 Web 取得会话上下文，并核对了事件表和主题的七天留存。 |
| 源码连接实际开发库 | 清空旧数据，初始化平台主题和事件表，执行 `make dev`。IAM 和 Ingest 迁移成功，Ingest 账本为 1，四个应用均就绪。通过 Web 登录、建规则和 HTTP 接入、推送样本；独立写入进程消费后，通过授权 API 查回同一事件，有消息分区的消费滞后为零。验收后撤除测试数据和本地进程，保留空主题和事件表供下次启动。 |
| 自带整栈 | 在开发服务器上从空卷启动独立 Compose 项目。管理员创建规则和 HTTP 接入后，暂停事件写入进程再推送日志。HTTP 返回 202，Kafka 有一条待处理事件，ClickHouse 当时为零条。恢复写入后经授权接口查回事件。重启四个依赖后再次登录，同一规则、接入、事件 ID 及消费位移均可核对。 |
| 加密与身份验证 | PG 使用 `verify-full` 执行查询，Redis TLS 执行 PING，ClickHouse HTTPS 检查事件表。三项均通过隔离 TLS 端点连接真实服务。Kafka 在隔离 broker 上通过 SASL/TLS 校验主题与消费组。四项均拒绝未受信任证书和主机名不匹配。Redis 同一测试键在 7 号库可读、0 号库不存在，测试后删除。 |
| 命令与回归 | `make config`、`make vet`、`make sqlc-vet`、`make test`、`make typecheck` 均通过。67 项脚本与 Compose 测试、138 项 Web 单测、23 项 Chromium E2E 均通过。五条 HTTP 日志从 Kafka 取到事件 ID，再经授权的 Ingest API 从独立 ClickHouse 库逐条回读。 |
| 集成与资源隔离 | `make integration ARGS=--clickhouse` 通过。需要创建测试账号和备份恢复的用例使用临时 ClickHouse；普通运行账号保持原有权限。开发依赖以显式端点接入，整栈空卷与 TLS 验收在单独的远端项目运行。 |

外接冷启动复现了 Ingest 迁移容器无法写入文件日志的问题。迁移任务已和常驻容器一样写标准输出，并有 Compose 回归覆盖。整栈和外接配置分别在 Compose 5.5.1 和 5.4.0 验证。

## 四、复验清单

**配置与注释一致性是独立交付门槛。** 审查覆盖根模板的全部公开键，包括注释掉的选项；逐个核对 IAM、Console、Ingest 的 `config.yaml` 和对应代码。Web 按其原生环境模板、服务端加载和调用位置核对。模块独有的嵌套配置、仅供测试工具使用的设置及 Compose 专用项记录实际归属。

1. **文件结构。** 在本地比较根 `.env` 与 `.env.example`。比对时屏蔽赋值内容，并允许可选项按部署启用；检查键是否遗漏、重复或过时，以及分组、顺序、注释归属和空行是否一致。私有覆盖另在本机按生效连接核对。CI 从公开模板生成临时配置，私有文件和值不进入仓库、测试日志或报告。
2. **字段与行为。** 按“环境键 → 模块 YAML 路径或 Web 环境入口 → 配置类型及校验 → 实际消费者”逐项定位。对标有默认值的项核对模板与模块缺省时的有效值，验证显式覆盖和空值。共享键在各消费模块逐一核对。Compose 服务名、容器内端口等有意覆盖须与渲染结果、对应部署说明一致。
3. **注释与证据。** 审查人逐项对照注释、代码和实际行为。例如 Redis 的 DB 应选中指定逻辑库，Kafka 的保留天数应在主题创建时生效，已有主题的维护方式应与说明一致。验收记录列出检查范围、未对齐项及复验结果，仅记录键名、归属、行为和结论。出现无读取方的键、未说明的覆盖、错误的默认值或误导性注释，须修正并复验后交付。

| 验收场景 | 通过条件 |
|---|---|
| 配置与注释一致性（必验） | 完成上述全量核对，提交脱敏检查结果。公开键均可追溯，未解决的结构、语义、注释及生效行为差异为零。 |
| 配置契约 | 表驱动测试覆盖缺省值、环境覆盖、显式空值、IPv4/IPv6/域名、非法端口、无效协议及含特殊字符的密码。公共配置中无旧键读取或旧错误提示。测试专用 URL 仅用于隔离资源和第三方工具。 |
| 本机与外部 TLS | 在隔离实例上分别测试明文默认值和加密连接。PG `verify-full`、Redis TLS、ClickHouse HTTPS、Kafka SASL/TLS 在信任正确时完成实际操作；不可信证书或主机名错误时失败。记录非默认端口、Redis 非零库号和不同 ACL 用户的读写结果。 |
| 自带整栈冷启动与重启 | `docker compose config` 核对注入范围；空卷启动后核对迁移、管理员、两个主题、留存和事件库。重启后已有账号、接入、规则、事件及消费者位移可继续使用。清理仅限测试项目。 |
| 应用容器外接 | 用隔离的可解析域名、非默认端口、独立账号和自定义库名实测示例命令。渲染与实际运行均无意外本地依赖启动或等待；迁移表、主题和事件只出现在预期目标，证书挂载对相应进程可读。 |
| 事件端到端 | 通过正常 HTTP 接入发送有唯一标识的样本，确认平台主题收到事件，写入进程提交消费位移，用 Ingest 已授权的事件查询接口从自定义库取回同一事件。验证接收成功但写入停机时可观测到积压，恢复写入后完成落库。 |
| 构建与回归 | 跑受影响的 Go/Node 单测、Compose 回归、`make config`、`make sqlc-vet` 和 `make integration ARGS="--docker --clickhouse"`。带事件存储的 Web E2E 使用显式隔离依赖及 `--clickhouse`，校验浏览器旅程及真实事件回查。产出各入口的实际结果，证书、密码、私有地址不进入测试报告。 |

此次调整只改变启动时选取的连接目标。复用现有连接池、批处理和迁移锁，事件写入/查询的热路径不增加配置查询或远程探测。切换前记录实际库名、主题、命名空间和消费组；初始化中途失败可按原目标重试。调错目标时先停受影响的写入和消费，恢复原配置后核对目标与位移。修改连接配置不会合并两个实例的数据，也不会轮换已有卷中的账号。
