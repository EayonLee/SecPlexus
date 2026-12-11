# SecPlexus Ingest

Ingest 接收 HTTP、Syslog 和 Kafka 安全日志，以一条接入绑定一条规则，当前解析器为官方 VRL。脚本输出源字段，规则映射生成 OCSF 事件。平台 Kafka 承接事件、诊断和已开启留存的原文，归档进程将事件和原文分别写入 ClickHouse。IAM 负责管理接口鉴权和审计。告警、关联、降噪等后续业务由消费标准事件的模块实现。

[本地启动与验证](#本地启动与验证) · [工作流程](#工作流程) · [接口与契约](#接口与契约) · [数据与存储](#数据与存储) · [开发与运维](#开发与运维)

## 本地启动与验证

在宿主机[安装 VRL 执行器](#本地-vrl-执行器)，再填写[根环境模板](../../../.env.example)中的连接和服务凭据。已有开发依赖时，从仓库根目录运行：

```sh
make config MODULES="iam console ingest web"
make dev MODULES="iam console ingest web"
```

`make dev` 先用重新编译的 Ingest 检查执行器版本。检查通过后一起重启接收和归档，使两者使用同一个可执行文件。检查失败时保留正在运行的进程。启动前检查平台 Kafka 主题和归档消费组访问。就绪探针检查 PostgreSQL 和 Redis；Kafka 的投递和归档进度需单独验证。

使用 Compose 启动应用、基础依赖和事件归档时运行 `make compose-up`。镜像固定基础镜像摘要，接收和归档共用同一镜像。容器以非 root 用户运行，默认接收服务网络连接并写入标准输出。CI 构建镜像并在无网络条件下检查归档配置。 [Dockerfile](Dockerfile) · [Docker 镜像最佳实践](https://docs.docker.com/build/building/best-practices/#pin-base-image-versions)

独立进程及容器的地址、证书和端口配置见[配置指南](../../../docs/development/configuration.md)。

在规则工作台贴入样例、运行脚本并保存规则。创建数据接入并绑定规则后再启用。HTTP 接入生成设备令牌，可用以下命令验证接入是否确认了测试报文。

```sh
curl --fail-with-body -X POST "${INGEST_BASE_URL}/api/v1/ingest/events/${INPUT_ID}" \
  -H "Authorization: Bearer ${INPUT_TOKEN}" \
  -H 'Content-Type: application/json' \
  --data '{"src":"192.0.2.12","dst":"198.51.100.4"}'
```

源码启动的默认地址是 `http://127.0.0.1:8082`。Compose 可经 Web 的同源入口访问。测试报文需符合绑定规则，回执 `accepted` 是接入已确认处理的报文数，`rejected` 是未确认的报文数。用接入诊断检查解析失败，用事件回查确认结果已到达 ClickHouse。

## 工作流程

```mermaid
flowchart LR
    H["HTTP 设备推送"] --> R["接收与分帧"]
    S["Syslog TCP / UDP"] --> R
    K["外部 Kafka 主题"] --> R
    R -->|启用原文留存，先确认投递| B["secplexus.ingest.source-records"]
    B --> G["原文归档组 secplexus-ingest-source-records"]
    G --> D["ClickHouse secplexus.source_records"]
    R --> V["解析日志，合并补充字段"]
    V --> M["按 OCSF 事件类映射"]
    M --> N["逐条校验 OCSF 候选"]
    N --> E["secplexus.ingest.events"]
    N --> F["secplexus.ingest.event-failures"]
    E --> A["归档消费组 secplexus-ingest-events"]
    A --> C["ClickHouse secplexus.events"]
    A -->|永久失败| F
    C --> Q["按事件 ID 与时间窗回查"]
    Q -->|单独鉴权与审计| D
```

| 环节 | 操作及定位入口 |
| --- | --- |
| HTTP | 按接入校验 Bearer 令牌。并发读取请求体数同时受请求数上限和在途字节预算约束。JSON 请求体作为一条报文，纯文本和 NDJSON 按行。用 `accepted` 定位已确认前缀，依 `Retry-After` 重送未确认后缀。确认未知时可能重复。 [设备推送路由](internal/router/device_events.go) |
| Syslog | 按接入监听 TCP 和 UDP，支持 RFC 3164、5424 和 TCP 分帧。部署时发布实际的监听端口。 [监听实现](internal/connection/syslog/listener.go) · [端口配置](../../../docs/design/architecture/03-deployment-architecture.md#syslog-端口) |
| 外部 Kafka | 从配置中的源主题消费。首次准备时固定本平台接收时间、执行快照和留存策略。平台确认事件或无正文诊断后提交源位点。相同的主题 UUID、分区、位点和候选位置产生相同事件 ID。命名凭据限定 bootstrap 地址，部署网络与 TLS 控制 broker 实际连通范围。 [消费与提交](internal/service/ingestion/kafka_source.go) · [配置](config.yaml) |
| 解析及确认 | 每个已启用接入绑定一条规则。报文分帧后交给所绑定规则的解析器。当前 VRL 从 `.message` 读取原始文本，从 `%received_at` 读取接收时间（Unix 毫秒）。每条报文可产生多个单独校验的事件候选。 [接收逻辑](internal/service/ingestion/record.go) · [VRL 契约](../../packages/rust/vrl-runner/src/engine.rs) · [OCSF 校验](internal/service/event/normalization.go) |
| 平台 Kafka | 图中是默认命名。三个主题及两个归档消费组由 `SPX_KAFKA_NAMESPACE` 与固定后缀组合。每套部署使用同一且唯一的命名空间。 [主题和组定义](schema/kafka-resources.json) · [主题管理](internal/connection/kafka/admin.go) |
| 归档及回查 | 归档进程确认 ClickHouse 写入、或确认永久失败已进入诊断主题后提交平台位点。按事件 ID 和发生时间窗读取 Event。 [归档循环](internal/service/archive/archive.go) · [事件仓储](internal/repository/eventstore/store.go) |

## 接口与契约

管理 API 前缀为 `/api/v1/ingest`。IAM 校验原会话和权限。管理接口采用平台的[响应与权限契约](../../packages/README.md#跨语言契约)，设备推送有自己的批次确认协议。

| 资源 | 契约 |
| --- | --- |
| `/inputs` | 管理接入及协议参数。绑定时提交规则 ID 与预期版本，厂商及产品来自规则。原文留存默认关闭，开启时配置保留天数和单条字节上限。 |
| `/parsing-rules` | 按名称、厂商或产品搜索。 `template=true` 筛选可用于接入的内置规则。保存 `definition` 与有序样例。定义包含带类型标记的解析器、补充字段和输出映射。更新和删除提交当前 `version`。 |
| `POST /parsing-rules/preview` | 支持解析字段和标准事件两个预览阶段。返回源字段类型、编译位置或归一化诊断。保存时服务端重新执行完整规则。 |
| `GET /parsing-rules/:id/preview` | 重放已保存的样例。 |
| `/event-schema` | 读取受支持的 OCSF 类、字段、约束和目录版本。 |
| `GET /events/:id` | 按非零 UUID 回查标准事件，使用 RFC 3339 的 `from` 与 `to`，限定在最多 31 天的半开区间。 |
| `GET /events/:id/raw-data` | 使用相同时间窗。事件查明来源定位键后读取原文。另需 `ingest.events.read_raw`，查看时写审计。 |
| `GET /events/:id/raw-data/download` | 下载原始字节，另需 `ingest.events.download_raw`，下载时写审计。 |
| `GET /inputs/:id/source-records/:record_id` | 用接入诊断给出的来源记录 ID 与 `received_at` 毫秒定位原文。需接入读取及原文权限，路径后加 `/download` 下载。 |

内置规则可查看和复制。规则目录登记固定 UUID、协议、带类型标记的解析器及随产品分发的样例。当前 VRL 变体的 `source_file` 指定要编入二进制的脚本。规则、脚本与样例由 Go 的 embed 在构建时打包。 [内置规则目录](schema/parsing_rules/builtin.json) · [规则定义](internal/service/parsingrule/definition.go)

安装按 UUID 同步，内容变化递增版本，重复安装同一内容保持版本。CI 验证数据库安装，并将随产品分发的样例和规则专用目录里的回归样例送入 OCSF 验证。 [输出校验器](schema/events/check_published.py)

## 数据与存储

| 存储 | 维护边界 |
| --- | --- |
| PostgreSQL | [迁移](migrations/postgresql)管理接入、规则、Kafka 分区执行快照和审计出箱。业务变更与审计在同一事务提交。 |
| Redis | [流量与限流键](schema/redis-keys.json)记录 HTTP 限流和按接入、UTC 分钟聚合的短期统计。统计区分接收、解析结论和标准输出。最近 20 条已确认诊断另有短期索引，只保存诊断和定位字段。 |
| Kafka | 标准与诊断主题默认保留 7 天。原文投递使用独立主题和消费组，Kafka 保留 24 小时供归档恢复。主题及组名以[资源契约](schema/kafka-resources.json)为准。 |
| ClickHouse | `events` 按时间 UTC 月分区，保存标准事件及检索投影。`source_records` 独立保存 `raw_data` 原字节，查询直接限制到期时间，TTL 负责清理。[事件投影](schema/events/projection.json) · [原文 DDL](migrations/clickhouse/00001_source_records.sql) |

### Event 字段与存储设计

平台契约 `v1` 固定采用 OCSF 1.10.0。[契约源](schema/events/event-contract.json)维护受支持类及平台补充，[生成脚本](schema/events/generate.py)根据固定上游版本生成[字段目录](schema/events/catalog.json)，[运行校验](internal/service/event/normalization.go)消费该目录。上游许可见 [LICENSE](schema/events/upstream/LICENSE) 和 [NOTICE](schema/events/upstream/NOTICE)。

HTTP 和 DNS 事件提供 `connection_info` 时，该对象必须包含 `direction_id`。内置规则在来源未提供方向时使用 OCSF 的未知值 `0`。 [OCSF 网络连接对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/network_connection_info.json)

事件标识使用 `metadata.uid`。厂商和产品对应 OCSF `metadata.product.vendor_name` 与 `metadata.product.name`。转换记录使用 `metadata.transformation_info_list`。平台上下文 `metadata.spx` 保存接入、规则版本、来源记录 ID、接收时间及留存决定。修改字段应同时核对 OCSF 的类型、基数、条件、枚举、字段公开 API 及物理投影。 [事件契约](../../../docs/plans/event-contract/spec.md) · [存储与恢复](../../../docs/plans/event-contract/storage.md)

## 开发与运维

### 按任务查代码

| 要修改的内容 | 入口和边界 |
| --- | --- |
| 服务启动、优雅关闭、运维命令 | [cmd](cmd) 分发命令，[bootstrap](internal/bootstrap) 一次性装配依赖。接收和归档是同一二进制的两个独立进程。 |
| API、鉴权、请求响应 | [router](internal/router) 在同一 Gin engine 下注册业务路由。[handler](internal/handler) 解析请求，[model](internal/model) 定义 HTTP 契约。管理接口复用平台 IAM 和 result，设备认证与批次确认独立。 |
| 接入配置和实收 | [input](internal/service/input) 管理协议参数、绑定和令牌，[ingestion](internal/service/ingestion) 负责实时接收、处置与确认。Syslog 分帧、Kafka 客户端与 VRL 管道在 [connection](internal/connection)。 |
| 规则与标准事件 | [parsingrule](internal/service/parsingrule) 校验规则并执行字段映射，[event](internal/service/event) 处理 OCSF 校验、元数据和导出。预览、CLI 和实收复用相同规则定义与校验器。 |
| 持久化 | [repository](internal/repository) 拥有 PostgreSQL 查询和事务。[eventstore](internal/repository/eventstore) 拥有 ClickHouse 投影与迁移，[observation](internal/repository/observation) 保存 Redis 限流和短期观测。 |

### 本地 VRL 执行器

Go 服务从 `PATH` 启动 `ingest-vrl`，通过私有管道核对协议和 [VRL 引擎](https://github.com/vectordotdev/vrl)版本。源码启动、规则诊断和容器使用相同的执行方式。执行器不监听端口，不接收数据库或 IAM 凭据。实收按规则 UUID 与版本缓存最多 128 条已编译规则。相同冷版本的并发请求共用一次编译，失败可重试。执行器中断时，外部 Kafka 位点不会得到确认。

1. 按当前代码的[执行器版本](../../packages/rust/vrl-runner/Cargo.toml)，在 [GitHub Releases](https://github.com/EayonLee/SecPlexus/releases) 找标签 `ingest-vrl-v<版本>`。下载对应平台的包及 `SHA256SUMS`。
2. 将下载包的 SHA-256 与 `SHA256SUMS` 中同名文件的记录比对。macOS 可用 `shasum -a 256 <文件>`，Linux 可用 `sha256sum <文件>`，Windows 可用 `Get-FileHash -Algorithm SHA256 <文件>`。
3. 解压后将可执行文件放进已加入 `PATH` 的工具目录。运行 `make config MODULES=ingest` 校验。缺失或版本不符时，启动在迁移前退出并提示安装。只构建 Go 程序时无需执行器。

| 平台 | 下载包 |
| --- | --- |
| Ubuntu 24.04 x86-64 | `ingest-vrl-linux-amd64.tar.gz` |
| Apple 芯片 Mac | `ingest-vrl-darwin-arm64.tar.gz` |
| Windows x86-64 | `ingest-vrl-windows-amd64.tar.gz` |

```sh
go run ./src/apps/ingest/cmd check-runner --print-path
go run ./src/apps/ingest/cmd check-rule --builtin fd834b21-9f44-48c3-83cf-ddcaaa49dec3 --received-at-ms 1787000000000 src/apps/ingest/schema/parsing_rules/testdata/skyeye/kafka-json/http-post-ipv6.input.log
```

VRL 执行器的开发、锁定依赖和构建规则归 [Rust 工作区](../../packages/rust/Cargo.toml)。按指定路径重放或诊断时，可向 `check-runner`、`check-rule` 或 `serve` 传入 `--runner`。

维护者发布执行器时，从通过 CI 的主分支提交创建与 Cargo 版本一致的标签，再从该标签运行 [Publish Ingest VRL](../../../.github/workflows/ingest-vrl-release.yml)。工作流会解包并用真实 Go 客户端校验各平台执行器，全部通过后发布下载包和校验和。发布后更新执行器二进制应提升 Cargo 版本并使用新标签。普通 CI 的 Linux 临时产物用于本次集成验收。

### PostgreSQL 查询与迁移

[业务 SQL](internal/repository/queries) 按资源维护，`make sqlc` 生成查询代码，`make sqlc-check` 检查漂移，`make sqlc-vet` 在隔离数据库验证查询。[Goose 基线](migrations/postgresql) 拥有 `ingest.goose_db_version` 迁移账本。接入更新在同一事务中核对绑定规则和版本、修改记录、写审计出箱。外部 IAM 投递在事务提交后进行。

开发启动先执行只读 `check-database`。如果目标模式已有业务表却没有当前账本，会在写入前停止。为本次未发布的迁移分配空数据库，原开发库不自动转换或删除。运维步骤见[配置指南](../../../docs/development/configuration.md)。归档还需要独立的 ClickHouse DDL，所以 [migrations](migrations) 按存储系统分目录。

### ClickHouse 事件存储

在根目录运行 `make event-store ACTION=check-event-store` 核对 schema 和归档权限。独立部署先运行 `init-event-topics` 和 `migrate-event-store`，再用 `check-kafka --store` 核对归档所需的主题及消费组权限，最后启动 `store-events`。`store-events` 的回环 `/health/ready` 分别报告 `events` 和 `source_records`，等待初次分配并且两条通道均能处理批次时返回 200。Compose 默认使用 8083，源码启动可通过 `SPX_INGEST_ARCHIVE_HEALTH_PORT` 指定固定端口。一条通道失败时独立重建消费者，从 broker 确认位点恢复。查询归档位点遇到协调器首次启动或换主时，最多额外查询四次，等待受请求截止时间约束。权限错误直接返回。没有拿到位点的原文不能标记为归档完成。源位点过期时核对受影响分区与缺口，保留消费组和主题身份。 [运行及恢复](../../../docs/plans/event-contract/storage.md)

### 修改已有主题的保留期

在部署配置更新 `SPX_KAFKA_RETENTION_DAYS`，核对事件归档消费组积压，再用 Kafka 管理权限调整现有事件和诊断主题并回读 `retention.ms`。初始化命令只创建缺失主题。原文传输主题保留 24 小时，业务留存由 ClickHouse 根据各接入的配置执行。记录变更生效前的最早位点。 [Kafka 主题配置](https://kafka.apache.org/42/configuration/topic-configs/)

### 运维命令与定位

使用 `ingest --help` 查看命令。`check-config` 和 `check-store-config` 检查运行设置，`check-kafka` 检查平台主题。开发日志按接收与归档分文件，容器输出由 Docker 收集。用请求 ID 或接入 ID 关联日志和审计，接收失败再查诊断主题和消费组进度。原文查看与下载具备独立权限，需等待 IAM 审计确认。原文缺行时用 Kafka 确认的分区、位点和归档进度区分积压与无法取回。普通事件详情可用 `format=ocsf` 下载上游事件 JSON。 [结构化日志与错误定位](../../../docs/development/observability.md)

停止接收时，HTTP 监听器与接入任务接收同一取消信号，连接池和执行器在工作任务退出后关闭。 [服务生命周期](internal/bootstrap/serve.go) · [接入监督](internal/service/ingestion/socket_inputs.go)

真实组件、备份恢复和浏览器测试见[测试指南](../../../docs/development/testing.md)。吞吐、P99 及包括执行器在内的内存比较见[容量验收](../../../tests/performance/README.md)和[当前迁移记录](../../../docs/plans/ingest-go-migration/plan.md)。
