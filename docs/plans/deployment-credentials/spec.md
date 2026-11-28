# 部署账号

PostgreSQL、Redis、Kafka、ClickHouse 每个依赖共用一个部署账号，默认用户名和密码均为 `secplexus`。Kafka 命名空间与 ClickHouse 事件库也默认使用 `secplexus`。外部数据源仍单独授权。IAM 首次创建 `admin`，初始密码为 `secplexus123456`，部署方可以覆盖。重复初始化保留账号、密码和会话。

Kafka 客户端和 broker 使用 SASL/PLAIN，Compose 内部监听器由容器网络隔离。公网或跨不可信网络连接使用 SASL/TLS。ClickHouse 使用镜像自带的账号和建库配置。[Kafka SASL](https://kafka.apache.org/42/security/authentication-using-sasl/) · [ClickHouse 容器部署](https://clickhouse.com/docs/install/docker)
