# Ingest｜日志接入、解析与标准事件存储

Ingest 通过 HTTP、Syslog 和 Kafka 接收安全日志，用解析规则把每条日志转换为标准 Event。Event 先发布到内部 Kafka，再由独立进程写入 ClickHouse。IAM 负责管理鉴权与审计，Web 提供数据接入和解析规则管理页面，经同源入口调用 Ingest。平台检测、关联和 Alert 生成属于后续模块。[Event 与 Alert](../../../docs/plans/event-contract/spec.md)

## Event 字段与存储设计

修改字段时，先看 `schema/events/` 下这四个文件。

| 文件 | 用途 |
| --- | --- |
| [event-contract.json](schema/events/event-contract.json) | **人工维护的契约源。** 固定 OCSF 和编译器版本，选定支持的事件类与字段。中文类别名在 `category_labels`，中文事件类型名在 `classes`，字段、释义及平台补充约束也在此维护。 |
| [generate.py](schema/events/generate.py) | **构建脚本。** 读取契约源和锁定版本的 OCSF 编译产物，合成字段目录，计算内容摘要。`--check` 检查生成结果与仓库一致。 |
| [catalog.json](schema/events/catalog.json) | **生成的字段目录。** 包含各事件类的字段路径、类型、必填条件及枚举。修改从契约源开始，再重新生成。 |
| [catalog.go](schema/events/catalog.go) | **Go 运行时加载入口。** 将 `catalog.json` 嵌入二进制，首次使用时加载并建立按类和字段路径的索引，供规则校验、字段查询 API 和存储投影使用。 |

当前平台契约 `v1` 的唯一领域标准是锁定的 OCSF `1.10.0`。厂商日志经规则映射到这套事件类、字段、枚举和约束。生成时将上游源码下载到临时目录。[`upstream/`](schema/events/upstream) 保存生成目录所用 OCSF 内容的 [Apache 2.0 许可](schema/events/upstream/LICENSE)及 [NOTICE](schema/events/upstream/NOTICE)。部署和运行读取内嵌目录，可在离线环境使用。

用 Python 3.14 和固定编译器版本生成或核对目录，命令在仓库根目录执行。

```sh
python -m pip install ocsf-schema-compiler==1.0.1
python src/apps/ingest/schema/events/generate.py
python src/apps/ingest/schema/events/generate.py --check
```

| 存储 | 内容 |
| --- | --- |
| PostgreSQL | 数据接入、规则、规则修订和待投递审计。 |
| Redis | HTTP 限流、实例租约、配置生效确认及接收统计。 |
| Kafka | 标准 Event 和独立的写入失败主题。失败记录含稳定原因和原消息坐标。 |
| ClickHouse `secplexus.events` | 类型化查询列及完整的 `event_json`。[物理投影](internal/repository/event/projection.json)与字段目录核对路径、类型和值域。 |

Event 的 OCSF 字段在 JSON 根级。通过 `metadata.uid` 查事件，通过 `metadata.spx` 查数据接入、规则修订、契约版本和解析状态。更新字段时一并检查 ClickHouse 投影。发布后的物理变更走前向迁移，运行时检查列、注释、约束、表引擎、排序键、分区和永久保留策略。[存储与变更设计](../../../docs/plans/event-contract/storage.md)

## 本地启动与验证

按 [根目录环境模板](../../../.env.example)填写凭据后运行 `make compose-up`。Compose 启动自带 PostgreSQL、Redis、Kafka 与 ClickHouse，初始化事件主题后启动写入进程。独立运行时须填写实际的 `SPX_KAFKA_BROKERS`，并按配置指南填写其他外部连接地址。源码启动时，Ingest 默认在 `127.0.0.1:8082` 监听。[配置指南](../../../docs/development/configuration.md)

使用已有依赖从源码运行应用时，在仓库根目录执行以下命令。已启动整栈 Compose 的部署可以直接创建规则。

```sh
make config MODULES="iam console ingest web"
make dev MODULES="iam console ingest web"
```

在「解析规则」新建 JSON 规则，事件类型选择「网络活动」，粘贴下方 JSON 作为日志样本。将 `activity` 映射到活动类型 ID、`src` 映射到源 IP、`dst` 映射到目的 IP，验证输出后保存规则。再在「数据接入」新建并启用绑定这条规则的 HTTP 数据接入，用一次性显示的设备令牌发送样本。源码直连用 Ingest 监听地址，默认 `http://127.0.0.1:8082`。整栈 Compose 用 Web 同源入口，默认 `http://127.0.0.1:5173`。

```sh
INGEST_BASE_URL=http://127.0.0.1:8082  # 整栈 Compose 默认使用 http://127.0.0.1:5173
curl --fail-with-body -X POST "${INGEST_BASE_URL}/api/v1/ingest/events/${INPUT_ID}" \
  -H "Authorization: Bearer ${INPUT_TOKEN}" \
  -H 'Content-Type: application/json' \
  --data '{"activity":1,"src":"192.0.2.12","dst":"198.51.100.4"}'
```

HTTP 返回的 `accepted` 是 Kafka 已确认的条数。完整链路由 `make compose-up` 启动，数据接入、Kafka 确认和 ClickHouse 已写入是三个不同的状态。

Syslog 详情显示 Ingest 服务内的监听状态。设备使用部署主机的地址和可访问端口。容器部署按需发布已登记的 TCP 或 UDP 端口。 [Compose 端口示例](../../../docs/design/architecture/03-deployment-architecture.md#syslog-端口)

### PostgreSQL 开发库恢复

如果启动报告数据库版本高于源码版本，或记录 `migration.failed` 且 `reason=baseline_conflict`，先核对连接的库和 Git 分支。后者表示首个迁移正在建表，但同名对象已经存在。常见于首发前的 Ingest 表仍在，当前 `ingest.goose_db_version` 中却没有版本 1 的成功记录。需要继续使用库中现有接入和规则时，使用与该库匹配的源码。

已确认使用首发前的旧开发库，且希望用当前结构重新开始时，停止访问该库的 Ingest 实例，备份并确认旧接入、规则及待发送审计的处理方式。由库所有者在目标库执行下列语句，再从仓库根目录运行 `make dev`。备份 schema 名称须未被占用。

```sql
ALTER SCHEMA ingest RENAME TO ingest_before_baseline;
```

新建的 `ingest` 使用空的接入和规则表。旧数据保存在原表中，可在 `ingest_before_baseline` 查阅。此操作范围限于 PostgreSQL 的 Ingest schema。

### ClickHouse 事件存储

通过 `SPX_CLICKHOUSE_HOST`、`SPX_CLICKHOUSE_PORT` 和 `SPX_CLICKHOUSE_TLS` 设置 HTTP(S) 接口。事件库由 `SPX_CLICKHOUSE_DATABASE` 指定，默认 `secplexus`。迁移、写入和查询共享 `SPX_CLICKHOUSE_USERNAME` 与 `SPX_CLICKHOUSE_PASSWORD`。Compose 创建该库和账号，外部部署需授予建表、写入和查询权限。

```sh
make event-store
make event-store ACTION=init-event-topics
make event-store ACTION=migrate-event-store
make event-store ACTION=check-event-store
make event-store ACTION=store-events
```

平台事件主题默认保留 7 天，配置键为 `SPX_KAFKA_RETENTION_DAYS`。先检查未消费位移，再显式变更已有主题并核对有效值。ClickHouse 永久保存已写入的事件，按发生时间使用 UTC 月分区。持有 `ingest.events.read` 的用户可调用 `GET /api/v1/ingest/events/:event_id`。传入非零 UUID 和 RFC 3339 时间参数 `from`、`to`，查询发生时间落在 `[from, to)` 的事件，跨度最多 31 天。参数错误返回 400，窗口内未找到返回 404。[请求校验](internal/handler/event.go) · [查询 SQL](internal/repository/event/store.go)

起始位移过期时，写入进程暂停受影响分区并记录 `ingest.events.offset_unavailable`，其他分区继续。保留原消费组和主题身份，核对缺口后再恢复。 [结构、查询和恢复](../../../docs/plans/event-contract/storage.md)

### 修改已有主题的保留期

在根 `.env` 设置 `SPX_KAFKA_RETENTION_DAYS`。已有主题由 Kafka 管理员修改，初始化命令只创建缺少的主题。

1. 检查事件写入消费组的积压和最老未消费记录。缩短之前确认未写入的事件仍落在新的保留范围内。
2. 使用 Kafka 管理工具更新两个平台业务主题的 `retention.ms`。使用默认命名空间时，主题是 `secplexus.ingest.events` 和 `secplexus.ingest.event-failures`。天数乘以 86,400,000 得到毫秒数。
3. 回读两个主题，确认 `retention.ms` 等于目标值、`cleanup.policy=delete`、`retention.bytes=-1`。再启动或重新创建 Ingest 与事件写入进程，观察消费进度。

整栈 Compose 可从 Kafka 容器执行管理命令。先通过 `docker compose ls` 确认项目名并设置 `COMPOSE_PROJECT_NAME`。下面以默认命名空间、3 天为例。

```sh
for topic in secplexus.ingest.events secplexus.ingest.event-failures; do
  docker compose --project-directory . --env-file .env -p "$COMPOSE_PROJECT_NAME" \
    -f deploy/compose/compose.yaml exec -T kafka /opt/kafka/bin/kafka-configs.sh \
    --bootstrap-server kafka:9092 --command-config /tmp/secplexus-kafka-client.properties --entity-type topics --entity-name "$topic" \
    --alter --add-config retention.ms=259200000
done
```

将 `--alter --add-config retention.ms=259200000` 换成 `--describe` 可回读配置。外接集群使用有权限的管理身份连接实际 broker。 [Kafka 主题配置](https://kafka.apache.org/42/configuration/topic-configs/)

## 接入与解析

| 协议 | 关键行为 |
| --- | --- |
| HTTP | Bearer 令牌按数据接入认证。支持 JSON 对象、数组和纯文本。按 `accepted` 和 `Retry-After` 重送未确认后缀。确认未知时重送可能产生重复。 |
| Syslog | 数据接入绑定 UDP/TCP 端口，识别 RFC 3164/5424 和 RFC 6587。UDP 送达量结合设备和主机计数核对。 |
| Kafka | 从外部 broker 与 topic 消费。平台 Kafka 确认发布后提交源位移。同一规则重读时 Event ID 保持稳定。外部接入的 SASL/TLS 由对应凭据配置提供。 |

数据接入引用整份规则 `parsing_rule_id`。按 `parse.mode` 提取字段。多类型规则使用首个匹配分支，单一类型直接使用预先选定的事件类。无分类的通用规则也能生成合规的 Base Event。实际报文按规则声明的来源编码解码，默认 UTF-8。粘贴样本作为 UTF-8 文本试算。

键值对的 `parse.kv.entry`、`parse.kv.delimiter`、`parse.kv.quote` 分别对应字段分隔符、键值分隔符、引号。分隔符解析配置 `parse.delimiter.separator`。省略 `parse.delimiter.columns` 时，源字段按位置产生 `field_1`、`field_2` 等名称。每条样本、Syslog 报文或 Kafka 消息应包含一条记录。引号内的换行属于字段内容。包含额外记录的报文标记为 `multiple_records`，归入解析失败。HTTP 纯文本批量接入按行拆分。

| 解析状态 | 标准化结果 |
| --- | --- |
| `ok` | 输出合规事件。管理员登录失败也可以解析成功。 |
| `partial` | 保留通过校验的字段。缺少类别必填项时输出 Base Event，并记录候选类及原因。 |
| `error` | 无规则、未匹配或无法解码时输出 Base Event，记录失败阶段和原因。 |

管理 API 使用 `/api/v1/ingest`，写入需通过 IAM 授权与 CSRF 校验。

- `/inputs` 管理数据接入、绑定和设备令牌。列表按 `parsing_rule_id` 筛选。绑定提交 `parsing_rule_id` 与 `expected_parsing_rule_version`，解绑提交 `unbind_parsing_rule`。`/inputs/counts-by-parsing-rule` 按规则 ID 统计绑定的数据接入数量。
- `/parsing-rules` 管理解析规则，`parse_type` 用于筛选和摘要，具体配置来自 `definition.parse.mode`。编辑提交 `expected_version`。
- `/parsing-rules/extract` 提取字段与类型，`/parsing-rules/validate` 返回各样本的 Event、字段诊断、待覆盖分支 `required_branches` 和整批结论 `verified`。每条样本的状态均为 `ok`，且每个待验证分支都被成功样本覆盖时，`verified` 才为真。新建和编辑提交的样本在写入前按相同条件重新试算。仅修改已验证规则的名称或描述时，可沿用验证记录。编辑预览传入 `parsing_rule_id` 与 `expected_parsing_rule_version`，由服务端按同一修订判断待验证分支。试算和保存传请求顶层 `samples`，最多 20 条，每条最多 64 KiB。样本由当前表单持有，数据库定义和修订保存验证摘要。摘要包含定义校验值、覆盖分支、时间及通过数。规则详情展示最近一次通过数和验证时间。
- `/parsing-rules/:id/revisions` 按修订倒序读取，`/parsing-rules/:id/revisions/:version` 返回指定修订的详情。用 `/parsing-rules/:id/revisions/:version/restore` 将已验证定义恢复为新修订。恢复仍需当前版本，审计保留来源修订。
- `/event-schema` 提供分类与事件类，`/event-schema/classes/:class_uid` 提供类内字段和条件组，`/event-schema/fields` 提供完整字段目录。规则编辑和试算使用同一目录修订。

两个列表始终返回分页结果，默认 20 条。规则的 `q` 匹配名称、描述、厂商和产品，`class_uid` 匹配任意已配置的事件类型，摘要通过 `class_uids` 返回这些类型。数据接入的 `q` 匹配名称、厂商和产品，`rule` 按规则 ID 筛选。事件类型由规则定义派生，数据接入数量按规则绑定外键统计。

新建规则在基础配置选择一个具体事件类型。已有多类型模板仍按配置分流。字段映射按标准字段、源字段、默认值排列。配置了源字段时，默认值只用于该字段缺失的记录。手动添加的样本值留在编辑会话。运行时自动生成事件 ID（`metadata.uid`）。

映射页常驻公共基础行和当前事件类的必配行。缺少必配映射时留在当前步骤。常用选配来自目录的 `recommended_mapping_paths`，可以在当前草稿中移除。标准字段类型由锁定的 OCSF 目录提供，源字段类型来自日志样本。[逐类映射审查](../../../docs/plans/ingest-rule-field-workflow/plan.md#逐类映射审查)

裁剪和解码可用当前日志样本预览结果。HTTP 方法从 OCSF 枚举选择，HTTP 状态码按 HTTP 协议校验为 100–599。事件预览可切换字段结果和 OCSF JSON。[标准与取值依据](../../../docs/plans/ingest-rule-field-workflow/plan.md#字段操作与预览布局)

首次安装的规则列表为空。先创建并验证解析规则，再将数据接入绑定到该规则。[向导与字段契约设计](../../../docs/plans/ingest-rule-field-workflow/spec.md)

规则名称必填，去除首尾空白后最多 100 个 Unicode 码点，使用数据库唯一索引查重。厂商、产品和描述必填。厂商和产品各最多 120 个码点，描述最多 1,000 个码点。保存遇到重名或修订冲突时，API 返回可定位的 `field_errors`。[规则向导](../../../docs/plans/ingest-rule-wizard/spec.md) · [校验规格](../../../docs/plans/ingest-rule-validation/spec.md) · [升级前检查](../../../docs/plans/ingest-rule-validation/plan.md#升级前检查)

Syslog 的 TCP 监听器在每个 Ingest 实例共用 256 条活跃连接的额度。读操作等待 2 分钟后超时，达到连接上限时关闭新连接。部署时可按实际设备量和连接行为分配实例。

### 平台 Kafka 与 ClickHouse

`kafka` 保存平台 Kafka 的地址、传输方式及保留期。事件主题、写入失败主题及消费组从同一个 `SPX_KAFKA_NAMESPACE` 派生，默认是 `secplexus.ingest.events`、`secplexus.ingest.event-failures` 和 `secplexus-ingest-events`。每套共享 Kafka 的部署使用固定且唯一的命名空间。平台主题默认保留 7 天，可通过 `SPX_KAFKA_RETENTION_DAYS` 调整。

独立运行时用 `SPX_KAFKA_BROKERS`、`SPX_KAFKA_SECURITY_PROTOCOL`、`SPX_KAFKA_TLS_CA_FILE` 配置平台连接，主题初始化、发布和消费共用 `SPX_KAFKA_USERNAME` 与 `SPX_KAFKA_PASSWORD`。迁移、常驻服务与写入进程使用同一组 ClickHouse 连接字段。写入 ClickHouse 的事件永久保存。

### 外部 Kafka 凭据

每条 Kafka 数据接入选择一个部署配置中的凭据名。平台保存名称，口令只从部署环境读取。凭据只能用于该配置登记的引导服务器。只在无认证集群使用空凭据。

```yaml
input:
  kafka:
    credentials:
      site-a:
        brokers: [broker-a.example:9093]
        security_protocol: sasl_ssl
        sasl_mechanism: SCRAM-SHA-256
        sasl_username: ingest-site-a
        sasl_password: "${SPX_INGEST_SOURCE_SITE_A_PASSWORD-}"
        tls_ca_file: /etc/secplexus/ca/site-a.pem
```

轮换时保留 `site-a`，更新 Ingest 的部署凭据并重启副本。缺少配置或引导服务器不匹配时，接入不会使用该凭据连接。平台 Kafka 和外部数据接入的凭据独立。 [Kafka 客户端安全配置](https://kafka.apache.org/42/security/)

## 维护与定位

`audit_outbox` 中 `rejected_at` 有时间的记录需要人工核查。IAM 暂时不可用或服务凭据失效会继续重试。内容被确定拒绝时保留原审计事实，并继续投递后续记录。

| 现象 | 从这里核对 |
| --- | --- |
| 请求未确认或返回 `503` | 查看数据接入状态、Kafka 确认时延、`spx_ingest_queue_depth`、`spx_ingest_publish_retry_total` 和 `spx_ingest_dropped_total`。 |
| 样本通过，实际解析失败 | 核对协议、编码、规则绑定与修订。用 `metadata.spx["parse.error"]`、`metadata.spx["parse.issues"]` 定位。 |
| 接入配置刷新失败 | 查 `dependency=input_configuration` 的 `dependency.unready` 日志。若 `reason` 为 `load_inputs`（加载配置）或 `participate`（登记实例），已有快照只在原有的 15 秒租期内有效，到期即停止受理。若为 `acknowledge`（确认激活状态），该实例立即清空快照，直到后续刷新成功才恢复受理。[刷新器](internal/input/refresh/refresher.go) |
| Kafka 有数据，ClickHouse 查不到 | 核对消费位移、写入失败主题、实库结构与写入权限，用事件 ID 和时间窗回查。 |
| 配置已更新，审计暂缺 | 按 `dependency=audit_delivery`（IAM 确认）或 `audit_outbox.list`、`audit_outbox.reject`、`audit_outbox.delete`（队列读写）检查 `dependency.unready` 与 `dependency.recovered`、IAM 服务权限和 `ingest.audit_outbox`。 |

管理操作与待投递审计由同一个 PostgreSQL 事务写入。重投沿用出箱记录的事件 ID 和入队时间，IAM 确认后方可移除待投递记录。

`GET /health/ready` 检查就绪，`GET /metrics` 查看运行指标。启动时 IAM 拒绝目录请求或凭据缺少必需动作会导致启动失败。IAM 暂不可达时，服务可以启动，就绪返回 503 并在后续探测中重试。首次确认权限后，设备接入的就绪检查仅依赖 Redis 与有效接入快照。升级解析规则审计命名时，先暂停旧版 Ingest 写入和审计投递，执行 IAM 和 Ingest 的 PostgreSQL 迁移，再启动新版服务。Ingest 迁移 00002 同步待投递记录的目标类型，保留事件 ID 和队列状态。升级前验证在用规则与代表性样本，记录源位移。首发 PostgreSQL 模式由 [建库基线](migrations/postgresql/00001_init.sql) 定义。规则保存与修订恢复使用同一套校验和归一化定义。样本验证复用保存时生成的解析计划，规则与修订按预期版本写入。[容量与资源预算](../../../docs/plans/event-contract/performance.md)

设备推送未获完整确认时，先用请求号查 `ingest.receive_rejected` 或 `ingest.delivery_unconfirmed`。后者分别记录入队数、已确认数和可向设备报告的连续确认数。用接入 ID、规则修订和时间段查 `parse.degraded` 及每分钟的异常摘要。追查入库时转到 `store-events` 进程，按主题、分区和位移核对 `ingest.events.batch_failed`。例如 `phase=commit_offsets` 且 `stored_confirmed>0` 表示写入已获确认，这批数据可能重放。

`spx_ingest_input_snapshot_age_seconds` 表示距上次成功确认快照的秒数，首次确认前为 0。`spx_ingest_kafka_offsets_rejected_total` 增长时，从 `kafka.partition.offset_unavailable` 日志定位数据接入和分区，再核对消费组提交位移、主题 UUID 和保留范围。`spx_ingest_audit_outbox_available` 为 0 时检查数据库连接，为 1 时可按最老等待时长和积压定位投递故障。指标按 [Prometheus 文本格式](https://prometheus.io/docs/instrumenting/exposition_formats/#text-based-format) 输出。

创建 Kafka 数据接入时填写 `kafka_start_position`。`earliest` 读取最早可用消息，`since_created` 按 Kafka 记录时间从接入创建时刻开始。两种选项都沿用已有提交位移，位移超出保留范围时暂停对应分区。按创建时间开始时，重启仍使用原时间下界。[franz-go 消费位移](https://pkg.go.dev/github.com/twmb/franz-go@v1.22.3/pkg/kgo#ConsumeStartOffset)

## 源码与验证入口

- 配置接入与规则修订的业务操作在 [service](internal/service)，包括管理事务提交后的审计投递。运行中的接入视图在 [input](internal/input)，[刷新器](internal/input/refresh)加载快照并确认实例激活状态。
- [parsingrule](internal/parsingrule) 定义字段与样本约束、验证摘要；预览和实时接收使用同一套解析器与归一化实现。流水线负责队列、分区与发布确认，独立的事件写入进程在 ClickHouse 写入得到确认后提交 Kafka 位移。
- 管理与启动：[router](internal/router) · [handler](internal/handler) · [cmd](cmd) · [config.yaml](config.yaml)
- 接收与解析：[channel](internal/input/channel) · [parser](internal/parsingrule/parser) · [normalizer](internal/parsingrule/normalizer) · [pipeline](internal/pipeline)
- 发布与事件存储：[publish](internal/pipeline/publish) · [事件写入器](internal/eventwriter) · [repository/event](internal/repository/event) · [数据库迁移](migrations)

```sh
go test -race ./src/apps/ingest/...
make integration
make test-e2e ARGS="ingest.spec.ts"
```

集成与浏览器测试使用显式配置的隔离 PostgreSQL、Redis 和 Kafka。事件存储测试用 `make integration ARGS="--clickhouse"`，配置本次测试独占的 `SPX_TEST_CLICKHOUSE_URL`。[测试与隔离](../../../docs/development/testing.md)


### 运行状态与位移

接入配置每 5 秒刷新。刷新故障的处理方式见[维护与定位](#维护与定位)。配置或规则错误只隔离对应来源。实例在 Redis 登记租期并确认实际采用的接入配置、凭据代次及规则修订。管理面只有在仍可受理的节点均确认并有监听或消费入口可用时才显示已生效。Kafka 批次发布前，按来源、主题 UUID 及分区登记已准备的位移和规则边界。已发布但确认不明的记录重试时沿用原配置。Broker 位移缺失或超出可用范围时暂停分区。归一化事件保留独立的来源记录 ID 与事件 ID。

接入详情从 Redis 读取最近五个分钟桶。接收与 Kafka 确认分开统计，进程纪元内按累积值合并。仍可受理的实例均有近期上报时，统计可用。历史确认时间过期且无法确定来源是否曾收到日志时，显示暂不可确认。事件表结构校验按已部署 DDL 核对。`ingest check-kafka --store` 检查写入消费组权限，`ingest check-event-store` 检查事件表及写入账号权限。[Kafka ACL](https://kafka.apache.org/42/security/authorization-and-acls/) · [ClickHouse CHECK GRANT](https://clickhouse.com/docs/reference/statements/check-grant)


### 事件字段的来源与约束

字段目录按 OCSF 类和对象发布必填及择一条件。缺少推荐项可以保存规则。时间和严重度允许使用平台回退，事件 ID 由平台生成。来源记录编号使用 `metadata.original_event_uid`，设备事件代码使用 `metadata.event_code`。用户管理的新规则使用 3007，3001 仅用于解释已有记录。

HTTP 请求或响应至少一侧有值，只有响应时需提供状态码。DNS 应答、漏洞与资源支持结构化数组；每个成员单独校验。来源报告 CVE、CWE 或厂商公告时，每条漏洞选取其中一种身份。发布校验在独立的上游编译产物上验证组合条件。维护入口和逐类推荐见[字段清单](../../../docs/plans/event-field-coverage/spec.md)。

接入 PATCH 至少包含一个变更指令。绑定解析规则时同时提交规则 ID 与预期修订；解绑单独提交。只有 HTTP 接入支持轮换推送令牌，其他协议返回请求错误。接入、解析规则、事件字段目录分别在 internal/router 中注册。
