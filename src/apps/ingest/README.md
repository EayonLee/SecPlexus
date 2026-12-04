# SecPlexus Ingest

Ingest 接收 HTTP、Syslog 和 Kafka 安全日志，以一条接入绑定一条规则，当前解析器为官方 VRL。脚本输出源字段，规则映射生成 OCSF 事件。平台 Kafka 承接事件、诊断和已开启留存的原文，归档进程将事件和原文分别写入 ClickHouse。IAM 负责管理接口鉴权和审计。告警、关联、降噪等后续业务由消费标准事件的模块实现。

[本地启动与验证](#本地启动与验证) · [工作流程](#工作流程) · [接口与契约](#接口与契约) · [数据与存储](#数据与存储) · [开发与运维](#开发与运维)

## 本地启动与验证

填写[根环境模板](../../../.env.example)中的连接和服务凭据。已有开发依赖时，从仓库根目录运行：

```sh
make config MODULES="iam console ingest web"
make dev MODULES="iam console ingest web"
```

`make dev` 在 Ingest 重新编译成功后一起重启接收和归档，使两者使用同一个可执行文件。启动前检查平台 Kafka 主题和归档消费组访问。

使用 Compose 启动应用、基础依赖和事件归档时运行 `make compose-up`。镜像固定基础镜像摘要，接收和归档共用同一镜像。容器以非 root 用户运行，默认接收服务网络连接并写入标准输出。CI 构建镜像并在无网络条件下检查归档配置。 [Dockerfile](Dockerfile) · [Docker 镜像最佳实践](https://docs.docker.com/build/building/best-practices/#pin-base-image-versions)

独立进程及容器的地址、证书和端口配置见[配置指南](../../../docs/development/configuration.md)。

在规则工作台贴入样例、运行脚本并保存规则。创建数据接入并绑定规则后再启用。HTTP 接入生成设备令牌，可用以下命令验证接入是否确认了测试报文。

```sh
curl --fail-with-body -X POST "${INGEST_BASE_URL}/api/v1/ingest/events/${INPUT_ID}" \
  -H "Authorization: Bearer ${INPUT_TOKEN}" \
  -H 'Content-Type: application/json' \
  --data '{"src":"192.0.2.12","dst":"198.51.100.4"}'
```

源码启动的默认地址是 `http://127.0.0.1:8082`。Compose 可经 Web 的同源入口访问。测试报文需符合绑定规则，返回中的 `accepted` 是接入已确认处理的报文数，`skipped` 是未匹配、已处理的报文数。用接入诊断检查解析失败，用事件回查确认结果已到达 ClickHouse。

## 工作流程

```mermaid
flowchart LR
    H["HTTP 设备推送"] --> R["接收与规则匹配"]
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
| HTTP | 按接入校验 Bearer 令牌。JSON 请求体作为一条报文，纯文本和 NDJSON 按行。用 `accepted + skipped` 定位已确认前缀，依 `Retry-After` 重送未确认后缀。确认未知时可能重复。 [设备推送路由](src/api/device_events.rs) |
| Syslog | 按接入监听 TCP 和 UDP，支持 RFC 3164、5424 和 TCP 分帧。部署时发布实际的监听端口。 [监听实现](src/sources/syslog.rs) · [端口配置](../../../docs/design/architecture/03-deployment-architecture.md#syslog-端口) |
| 外部 Kafka | 从配置中的源主题消费。首次准备时固定本平台接收时间、执行快照和留存策略。平台确认事件或无正文诊断后提交源位点。相同的主题 UUID、分区、位点和候选位置产生相同事件 ID。命名凭据限定 bootstrap 地址，部署网络与 TLS 控制 broker 实际连通范围。 [消费与提交](src/sources/kafka.rs) · [配置](config.yaml) |
| 解析及确认 | 每个已启用接入绑定一条规则。接入经匹配后交给规则所选的解析器。当前 VRL 从 `.message` 读取原始文本，从 `%received_at` 读取接收时间（Unix 毫秒）。每条报文可产生多个单独校验的事件候选。 [接收逻辑](src/inputs/receive.rs) · [VRL 契约](src/parsing_rules/vrl.rs) · [OCSF 校验](src/events.rs) |
| 平台 Kafka | 图中是默认命名。三个主题及两个归档消费组由 `SPX_KAFKA_NAMESPACE` 与固定后缀组合。每套部署使用同一且唯一的命名空间。 [主题和组定义](schema/kafka-resources.json) · [主题管理](src/kafka/admin.rs) |
| 归档及回查 | 归档进程确认 ClickHouse 写入、或确认永久失败已进入诊断主题后提交平台位点。按事件 ID 和发生时间窗读取 Event。 [归档循环](src/archive.rs) · [事件仓储](src/repository/event_store.rs) |

## 接口与契约

管理 API 前缀为 `/api/v1/ingest`。IAM 校验原会话和权限。管理接口采用平台的[响应与权限契约](../../packages/README.md#跨语言契约)，设备推送有自己的批次确认协议。

| 资源 | 契约 |
| --- | --- |
| `/inputs` | 管理接入及协议参数。绑定时提交规则 ID 与预期版本，厂商及产品来自规则。原文留存默认关闭，开启时配置保留天数和单条字节上限。 |
| `/parsing-rules` | 按名称、厂商或产品搜索。 `template=true` 筛选可用于接入的内置规则。保存 `definition` 与有序样例。定义包含匹配条件、带类型标记的解析器、补充字段和输出映射。更新和删除提交当前 `version`。 |
| `POST /parsing-rules/preview` | 分别试验匹配、解析字段或标准事件。返回源字段类型、编译位置或归一化诊断。保存时服务端重新执行完整规则。 |
| `GET /parsing-rules/:id/preview` | 重放已保存的样例。 |
| `/event-schema` | 读取受支持的 OCSF 类、字段、约束和目录版本。 |
| `GET /events/:id` | 按非零 UUID 回查标准事件，使用 RFC 3339 的 `from` 与 `to`，限定在最多 31 天的半开区间。 |
| `GET /events/:id/raw-data` | 使用相同时间窗。事件查明来源定位键后读取原文。另需 `ingest.events.read_raw`，查看时写审计。 |
| `GET /events/:id/raw-data/download` | 下载原始字节，另需 `ingest.events.download_raw`，下载时写审计。 |
| `GET /inputs/:id/source-records/:record_id` | 用接入诊断给出的来源记录 ID 与 `received_at` 毫秒定位原文。需接入读取及原文权限，路径后加 `/download` 下载。 |

内置规则可查看和复制。规则目录登记固定 UUID、协议、带类型标记的解析器及随产品分发的样例。当前 VRL 变体的 `source_file` 指定要编入二进制的脚本。运行 `pnpm catalogs:generate` 更新嵌入入口。 [内置规则目录](schema/parsing_rules/builtin.json) · [Serde 带标签枚举](https://serde.rs/enum-representations.html#internally-tagged)

安装按 UUID 同步，内容变化递增版本，重复安装同一内容保持版本。CI 验证数据库安装，并将随产品分发的样例和规则专用目录里的回归样例送入 OCSF 验证。 [输出校验器](schema/events/check_published.py)

## 数据与存储

| 存储 | 维护边界 |
| --- | --- |
| PostgreSQL | [迁移](migrations/pg)管理接入、规则、Kafka 分区执行快照和审计出箱。业务变更与审计在同一事务提交。 |
| Redis | [流量与限流键](schema/redis-keys.json)记录 HTTP 限流和按接入、UTC 分钟聚合的短期统计。统计区分来源、未匹配报文和标准输出。最近 20 条已确认诊断另有短期索引，只保存诊断和定位字段。 |
| Kafka | 标准与诊断主题默认保留 7 天。原文投递使用独立主题和消费组，Kafka 保留 24 小时供归档恢复。主题及组名以[资源契约](schema/kafka-resources.json)为准。 |
| ClickHouse | `events` 按时间 UTC 月分区，保存标准事件及检索投影。`source_records` 独立保存 `raw_data` 原字节，查询直接限制到期时间，TTL 负责清理。[事件投影](schema/events/projection.json) · [原文 DDL](migrations/clickhouse/00001_source_records.sql) |

### Event 字段与存储设计

平台契约 `v1` 固定采用 OCSF 1.10.0。[契约源](schema/events/event-contract.json)维护受支持类及平台补充，[生成脚本](schema/events/generate.py)根据固定上游版本生成[字段目录](schema/events/catalog.json)，[运行校验](src/events.rs)消费该目录。上游许可见 [LICENSE](schema/events/upstream/LICENSE) 和 [NOTICE](schema/events/upstream/NOTICE)。

HTTP 和 DNS 事件提供 `connection_info` 时，该对象必须包含 `direction_id`。内置规则在来源未提供方向时使用 OCSF 的未知值 `0`。 [OCSF 网络连接对象](https://github.com/ocsf/ocsf-schema/blob/v1.10.0/objects/network_connection_info.json)

事件标识使用 `metadata.uid`。厂商和产品对应 OCSF `metadata.product.vendor_name` 与 `metadata.product.name`。转换记录使用 `metadata.transformation_info_list`。平台上下文 `metadata.spx` 保存接入、规则版本、来源记录 ID、接收时间及留存决定。修改字段应同时核对 OCSF 的类型、基数、条件、枚举、字段公开 API 及物理投影。 [事件契约](../../../docs/plans/event-contract/spec.md) · [存储与恢复](../../../docs/plans/event-contract/storage.md)

## 开发与运维

### 代码目录与平台契约

`main.rs` 是命令入口。`startup/` 装配接收及归档。按职责到 `sources/` 查协议，到 `inputs/` 查接入配置和接收逻辑，到 `parsing_rules/` 查规则定义、解析器、预览和内置规则，到 `events.rs` 查 OCSF 校验，到 `archive.rs` 查交付。HTTP 资源在 `api/`，查询和存储在 `repository/`，共享 Kafka 管理及分区交接在 `kafka/`。原生连接、日志和 IAM 调用复用[共享 crate](../../packages/README.md#rust-crate)。

### Rust 开发

构建使用仓库固定的 Rust 工具链。librdkafka 需要 C 工具链、CMake 和 OpenSSL 开发库。Linux 和 macOS 使用 `pkg-config` 查找系统库。Windows x64 安装 Visual Studio C++ Build Tools，通过 vcpkg 安装 `openssl:x64-windows`，将 `OPENSSL_DIR` 和 `OPENSSL_ROOT_DIR` 指向 vcpkg 的 `installed/x64-windows`，并将其中的 `bin` 加到 PATH 以加载 OpenSSL DLL。 [rust-openssl 构建文档](https://docs.rs/openssl/latest/openssl/#building) · [Windows CI 配置](../../../.github/workflows/ci.yml)

用 [rustup](https://rustup.rs/) 安装 Rust。仓库根目录的 `rust-toolchain.toml` 选择版本。启动脚本优先使用 PATH 中的 Cargo，其次检查 rustup 的标准安装目录。直接运行 Cargo 命令时，在当前终端加载 rustup 的环境配置或将 Cargo 的 `bin` 目录加入 PATH。

开发和测试构建默认仅保留文件名和行号，用于定位错误堆栈并缩小 `target/debug/`。需要在调试器里查看局部变量时，用 `CARGO_PROFILE_DEV_DEBUG=2` 运行开发构建。 [Cargo 调试信息级别](https://doc.rust-lang.org/cargo/reference/profiles.html#debug)

实时接入共用一个编译缓存和同一池 CPU 额度。规则 ID 与版本决定可复用的编译产物。同一版本的并发缓存未命中合并编译，达到容量时逐条淘汰。阻塞任务持有实际使用的 CPU 和报文字节额度，调用方取消等待后也按任务生命周期释放。 [执行预算与缓存](src/inputs/execution.rs)

```sh
cargo test --locked -p spx-ingest
cargo clippy --workspace --locked --all-targets -- -D warnings
cargo bench --locked -p spx-ingest --bench sample-processing
cargo run --locked -p spx-ingest -- check-rule --builtin fd834b21-9f44-48c3-83cf-ddcaaa49dec3 --received-at-ms 1787000000000 \
  src/apps/ingest/schema/parsing_rules/testdata/skyeye/kafka-json/http-post-ipv6.input.log
```

目录漂移检查使用 `ocsf-schema-compiler==1.0.1` 执行 `python src/apps/ingest/schema/events/generate.py --check`。CI 读取内置规则目录，调用实际二进制生成事件并校验固定版本的 OCSF 输出。 [输出校验器](schema/events/check_published.py)真实组件和容量验证见[测试指南](../../../docs/development/testing.md)及[容量规范](../../../docs/plans/event-contract/performance.md)。

### PostgreSQL 查询

复杂 SQL 放在 [sql/queries](sql/queries) 中，各资源对应[仓储](src/repository)。修改查询或表结构后，在隔离 PostgreSQL 上运行迁移，再从模块目录执行 `cargo sqlx prepare -- --locked` 更新离线元数据。验证用 `cargo sqlx prepare --check -- --locked`。CI 也会跑这一步。

`ingest migrate` 维护 `public.spx_ingest_migrations`。开发启动在应用迁移之前调用只读的 `ingest check-database` 核对数据库基线。发现已有 `ingest` schema 且缺少当前迁移账本时，先核对连接的库和源码版本。需要继续使用旧接入、规则和待投递审计时，使用与该库匹配的源码。切换到当前开发基线时，按[开发基线重建](../../../docs/development/configuration.md#未发布开发基线的重建)分配独立资源。

### ClickHouse 事件存储

在根目录运行 `make event-store ACTION=check-event-store` 核对 schema 和归档权限。独立部署先运行 `init-event-topics` 和 `migrate-event-store`，再用 `check-kafka --store` 核对归档所需的主题及消费组权限，最后启动 `store-events`。`store-events` 的回环 `/health/ready` 分别报告 `events` 和 `source_records`，等待初次分配并且两条通道均能处理批次时返回 200。Compose 默认使用 8083，源码启动可通过 `SPX_INGEST_ARCHIVE_HEALTH_PORT` 指定固定端口。一条通道失败时独立重建消费者，从 broker 确认位点恢复。源位点过期时核对受影响分区与缺口，保留消费组和主题身份。 [运行及恢复](../../../docs/plans/event-contract/storage.md)

### 修改已有主题的保留期

在部署配置更新 `SPX_KAFKA_RETENTION_DAYS`，核对事件归档消费组积压，再用 Kafka 管理权限调整现有事件和诊断主题并回读 `retention.ms`。初始化命令只创建缺失主题。原文传输主题保留 24 小时，业务留存由 ClickHouse 根据各接入的配置执行。记录变更生效前的最早位点。 [Kafka 主题配置](https://kafka.apache.org/42/configuration/topic-configs/)

### 运维命令与定位

使用 `ingest --help` 查看命令。`check-config` 和 `check-store-config` 检查运行设置，`check-kafka` 检查平台主题。开发日志按接收与归档分文件，容器输出由 Docker 收集。用请求 ID 或接入 ID 关联日志和审计，接收失败再查诊断主题和消费组进度。原文查看与下载具备独立权限，需等待 IAM 审计确认。原文缺行时用 Kafka 确认的分区、位点和归档进度区分积压与无法取回。普通事件详情可用 `format=ocsf` 下载上游事件 JSON。 [结构化日志与错误定位](../../../docs/development/observability.md)

停止接收时，所有协议任务同时收到关闭信号。Syslog 停止监听后等待已接收报文的 TCP 任务。协议任务共用 15 秒关闭窗口，超时记录接入 ID。 [通道监督](src/sources.rs)
