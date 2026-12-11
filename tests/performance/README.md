# Ingest HTTP 容量对照

在一台 Linux 或 macOS 负载机上顺序运行基线和候选服务。负载路径从设备 HTTP 接口经过 Redis 限流、规则执行和 Kafka 发布确认。每轮比较前会实际启动 IAM、校验依赖并运行被测版本自己的迁移。需要提供四个已编译的发行二进制，不会自动编译 Rust 或启动本地基础设施。

| 环境变量 | 用途 |
| --- | --- |
| `SPX_BENCH_BASELINE` | 迁移前已验证的 Rust Ingest 服务可执行文件 |
| `SPX_BENCH_CANDIDATE` | 候选 Go Ingest 服务可执行文件 |
| `SPX_TEST_VRL_RUNNER` | 与候选服务协议及 VRL 版本一致的发行执行器 |
| `SPX_BENCH_IAM` | 这次两组共用的 IAM 服务可执行文件 |

从仓库根目录执行。依赖沿用[隔离测试配置](../../docs/development/testing.md)，四项均须配置，包括 `SPX_TEST_CLICKHOUSE_URL`。测试 Kafka 使用独占随机主题和明文测试连接。需要可创建、删除临时库和主题的测试账号。不要使用开发数据或生产账号。

```sh
node tests/performance/ingest-http.mjs
# 三轮长样本复核，每个服务每轮 5000 次请求
node tests/performance/ingest-http.mjs --records 5000
```

1. 工具先核对 PostgreSQL、Redis、Kafka、ClickHouse 可达性。每个服务实例使用专属 PostgreSQL 和 ClickHouse 库、Kafka 命名空间、HTTP 端口和设备凭据。退出时回收本轮的进程、数据库、Kafka 主题和设备 Redis 键。
2. 三轮分别采用 Rust → Go、Go → Rust、Rust → Go。每个实例先完成 64 次热身，再用 8 个并发客户端发送 1,000 次单报文 HTTP 请求。两组启用原文留存并映射相同的源 IP，均分配 8 个解析 worker。负载机和依赖服务的资源、网络、日志级别、二进制编译选项应在六次运行期间保持稳定。
3. 每次 HTTP 请求必须返回 202，且一条成功、零条拒绝。计时结束后核对事件与原文主题的实际末位点、诊断数为零、事件与原文唯一标识的对应关系和保留字节。测量阶段不启动归档消费者。
4. 输出每个二进制的 SHA-256、每轮每秒请求数、HTTP 请求 P99 毫秒及每 100 毫秒采样的服务进程树 RSS 峰值（KiB），含 Go 子进程执行器。独立比较三轮中位数，吞吐至少为基线的 90%，P99 至多为 115%，采样峰值 RSS 至多为 120%。违反任一阈值或投递不完整均返回非零。

RSS 采样可能漏掉极短的峰值；它是进程树常驻内存指标，父子进程共享页可能同时计入。该用例覆盖固定并发下的端到端 HTTP 接收确认，不代表全协议生产容量。持续负载、重放追赶、真实报文分布和 ClickHouse 可回查延迟仍按[容量验收](../../docs/plans/event-contract/performance.md)单独测量。

每轮默认 1000 次，可用 `--records` 指定 1000–25000。方法不变，每轮先核验完整性，再计算三轮的独立中位数。见[本次迁移的实测记录](../../docs/plans/ingest-go-migration/capacity.md)。
