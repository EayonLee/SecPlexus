# 基础设施连接配置

已实施。源码和 Docker Compose 的实测结果见[验收记录](plan.md#三验收记录)。

## 用户怎么填

复制根 `.env.example` 到私有 `.env`。本机运行默认连接回环地址，换成远程服务时填写实际域名或 IP、端口和凭据。端口使用单独的配置项；Kafka 按客户端约定填写一个或多个含端口的 broker 地址。注释说明用途、单位和启用条件，安装步骤集中在配置指南。

```dotenv
# ------------------------------------------------------------
# ------------------------ PostgreSQL ------------------------
# ------------------------------------------------------------
# 数据库地址，支持 IP 或域名。
SPX_POSTGRESQL_HOST=127.0.0.1
SPX_POSTGRESQL_PORT=5432
SPX_POSTGRESQL_DATABASE=secplexus
SPX_POSTGRESQL_USER=secplexus
SPX_POSTGRESQL_PASSWORD=secplexus

# TLS 模式。需要校验服务端证书和域名时设为 verify-full。
# SPX_POSTGRESQL_SSLMODE=disable

# ------------------------------------------------------------
# -------------------------- Redis ---------------------------
# ------------------------------------------------------------
# Redis 地址，支持 IP 或域名。
SPX_REDIS_HOST=127.0.0.1
SPX_REDIS_PORT=6379
SPX_REDIS_USER=secplexus
SPX_REDIS_PASSWORD=secplexus

# 全平台共用的 Redis 逻辑库编号，默认使用 0 号库。
SPX_REDIS_DB=0
# 服务端要求加密连接时设为 true。
# SPX_REDIS_TLS=false

# ------------------------------------------------------------
# -------------------------- Kafka ---------------------------
# ------------------------------------------------------------
# 集群连接地址，每项填写主机和端口，多个地址用逗号分隔。
SPX_KAFKA_BROKERS=127.0.0.1:9092

# sasl_plaintext 使用账号密码认证，连接未加密。需要加密时设为 sasl_ssl。
SPX_KAFKA_SECURITY_PROTOCOL=sasl_plaintext
SPX_KAFKA_USERNAME=secplexus
SPX_KAFKA_PASSWORD=secplexus
# SASL 认证机制，按集群要求选择 PLAIN、SCRAM-SHA-256 或 SCRAM-SHA-512。
# SPX_KAFKA_SASL_MECHANISM=PLAIN
# 集群使用私有 CA 时填写 CA 证书文件路径。
# SPX_KAFKA_TLS_CA_FILE=

# 平台主题和消费组的名称前缀。多套部署共用 Kafka 时应分别设置。
SPX_KAFKA_NAMESPACE=secplexus
# 平台主题的消息保留天数。修改已有主题时需同步更新 Kafka 主题配置。
SPX_KAFKA_RETENTION_DAYS=7

# ------------------------------------------------------------
# ------------------------ ClickHouse ------------------------
# ------------------------------------------------------------
# ClickHouse 地址，支持 IP 或域名。端口填写 HTTP 接口端口。
SPX_CLICKHOUSE_HOST=127.0.0.1
SPX_CLICKHOUSE_PORT=8123
SPX_CLICKHOUSE_DATABASE=secplexus
SPX_CLICKHOUSE_USERNAME=secplexus
SPX_CLICKHOUSE_PASSWORD=secplexus

# 使用 HTTPS 时设为 true，并将 PORT 改为服务商提供的 HTTPS 端口。
# SPX_CLICKHOUSE_TLS=false
```

## 三种运行方式

| 运行方式 | 连接目标与操作 |
|---|---|
| 源码或独立进程 | 应用读取分项配置。使用标准端口的云服务只需修改主机及相应认证、TLS 设置。完整事件链路还需要准备 Kafka 主题、迁移 ClickHouse 并运行独立的事件写入进程。 |
| 默认整栈 Compose | 一条 `make compose-up` 启动自带依赖。容器通过服务名和内部端口相连。PG、Redis 保留宿主机回环访问；定制宿主机发布端口属于 Compose 的 `ports` 设置。Kafka、ClickHouse 默认只供容器网络访问。 |
| 应用容器接已有基础设施 | 在基础 Compose 上显式叠加外接配置，复用根文件中的连接值。外接组件退出本次启动集合，对应的迁移、初始化、写入、查询均连接同一外部目标。默认模板里无需增加部署模式变量。 |

默认端口表示所选协议的客户端连接端口。主机字段允许域名、IPv4、IPv6；TLS 按所填主机校验证书。主机字段不接受整条 URL。私有证书的信任配置和容器挂载方式写进部署指南。程序在启动时读取配置，凭据仅传给需要的进程。

## 实施边界

### 配置与注释一致性（必验）

根 `.env.example` 是面向用户的配置清单，根 `.env` 使用相同的公开键、分组、顺序、说明文字和段落间距，包括以注释展示的可选项。私有文件按部署保留实际值和已启用的可选项。例如模板中的 Redis 用户为 `secplexus`，现场使用 `default` 时保留现场值。

同一项配置在根模板、所属模块的 YAML、代码、启动脚本和部署说明中须使用相同术语，并对用途、类型、单位、有效取值、默认值、缺省或留空行为、适用启动方式给出一致解释。注释放在对应项或相邻配置组上方；简单项共用一句，涉及凭据、TLS、保留期或启动方式差异的说明紧靠对应项。每项说明都应能从加载和使用该值的代码得到验证。

### 模块归属与数据

- 环境变量映射和默认值归对应模块 YAML；根模板展示同样的值。Go 客户端可以在内存中构造驱动所需地址。公开配置移除 `SPX_POSTGRESQL_URL`、`SPX_REDIS_URL`、`SPX_CLICKHOUSE_URL`、`SPX_INGEST_CLICKHOUSE_DATABASE`，直接替换调用方，不设旧键别名。
- IAM 使用 PG 和 Redis；Ingest 使用四种组件；Console 和 Web 继续经服务接口工作。ClickHouse 库名归部署，事件表、投影与结构检查归 Ingest。平台 Kafka 和用户接入的外部 Kafka 保留各自的凭据边界。
- 只调整连接契约。PG 表、Redis 键、Kafka 位移、ClickHouse 事件与月分区沿用现有定义。事件永久保留；Kafka 平台主题默认保留七天。切换目标不会迁移存量数据。开发初期无需历史兼容层，私有配置中的有效连接应在实施时原位整理。
- 成功标准是用同一套公开字段，在本机及容器中分别读写预期实例，事件经 Kafka 写入指定 ClickHouse 库后可由 Ingest API 回查。完整验收步骤见[实施计划](plan.md)。

分项主机和端口参考 GitLab 的本机 Redis 配置；容器内部服务名与 Kafka broker 列表参考 Sentry 自托管。容器端口与宿主机发布端口的边界遵循 Docker Compose 的网络模型。[GitLab Redis](https://docs.gitlab.com/omnibus/settings/redis/) · [Sentry Compose](https://github.com/getsentry/self-hosted/blob/master/docker-compose.yml) · [Docker Compose 网络](https://docs.docker.com/compose/how-tos/networking/)
