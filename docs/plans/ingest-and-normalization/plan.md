# 实施与验收

本页保留早期接入与解析产品的决策依据。当前规则工作台使用[单页 VRL 规则契约](../ingest-parser-model/spec.md)，服务架构与验收使用[Go 迁移计划](../ingest-go-migration/plan.md)。

依据 [spec.md](spec.md)。按测试先行推进：每项先写失败测试，再实现。测试分层按 [testing.md](../../development/testing.md) 判定表执行。

## 依赖关系

四条主线，骨架先行：

1. 服务骨架 + 配置 + IAM 接入是其余一切的地基，必须最先。
2. 解析层（格式探测 + 解析引擎）不依赖任何外部组件，可与骨架并行开发、独立交付。
3. 三通道（HTTP / syslog / Kafka）依赖骨架与解析层，三者在骨架就绪后可并行。
4. connectors 注册表与热重载依赖骨架；syslog 通道依赖注册表。

```
骨架/配置/IAM ──┬── HTTP 通道 ──┐
               ├── Kafka 通道 ──┼── 发布(parse.outcome 语义) ── 集成验收
               └── 注册表 ── syslog 通道
解析层(探测+解析规则) ────────────────┘
```

## 任务

### 第一组：服务骨架与配置

- [x] 失败测试先行：`check-config` 对缺失必填项（Kafka brokers、IAM token）报字段级错误；未知字段拒绝。
- [x] `src/apps/ingest` 骨架：`cmd`（check-config/serve）、`internal/{config,bootstrap,router,handler}`，复用 `httpx`/`logging`/`result`/`iamclient`/`configuration`。migrate 命令与第一张迁移表一起在第五组落地——没有表的 migrate 是空壳。
- [x] `src/apps/ingest/config.yaml`：监听（默认端口 8082）、Kafka、Redis、IAM `service_clients`、通道开关，全部白话注释。
- [x] 根 `.env.example` 增加 `SPX_INGEST_*` 分区；`Makefile`/根启动脚本纳入 ingest。
- [x] `deploy/docker/go.Dockerfile` 的 `ARG APP=ingest` 构建路径验证。
- [x] IAM 不新增权限点（全员可见决策）；数据接入页面挂在主导航「数据源」分组。

### 第二组：解析层（无外部依赖）

- [x] 失败测试先行：格式探测表驱动用例（JSON/CEF/KV/纯文本/畸形输入）。
- [x] 分层接口：`Parser interface` + `Factory` 注册表（构造期预编译、运行期零准备）；线格式解析与规则映射两层职责分离。
  - 与计划的偏差：注册表登记的是**构造函数**而不是现成实例——regex/kv/delimiter 需要规则参数，且正则必须在构造期编译，裸 `map[string]Parser` 无法表达这一点。
- [x] 五个 Parser 实现：json、regex、kv、delimiter、cef。全部标准库实现，**未引入任何新依赖**。
  - json：单对象/数组/NDJSON 统一流式解码（`{` 开头既可能是单对象也可能是 NDJSON，只按首字节判断会漏）。
  - cef：手写（spec 允许的 AiSOC 式方案）；头部 7 段只切 7 次以免截断含 `|` 的扩展值；扩展区条目边界按「后面是否紧跟 key=」判定，否则含空格的值（msg、cmd）会被截断。
  - kv：状态机；默认支持双引号（logfmt 主流写法），转义只对 CEF 开启（Windows 路径里的 `\t` 不能被吃掉）。
  - 延后：`leodido/go-syslog/v4` 与 go-grok 随 syslog 通道（第三组）引入，当前无消费方。
- [x] 工程约束落地（解析层部分）：正则预编译缓存、NDJSON 流式解码、构造期校验。
  - 延后到第三组（通道层）：worker 池、批处理、sync.Pool、panic recover、优雅停机——这些只有在有接收端与发布端之后才成立，现在写是空转。基准显示 56 allocs/op，池化收益需要结合真实管线测，不先猜。
- [x] 容量基准测试：单核实测 CEF 3135 ns/op（319k 条/秒）、JSON 2238 ns/op（447k 条/秒）；5 万 EPS 仅占 0.16 核。端到端 P99 与 GC 指标待第三组有完整管线后测。
- [x] 失败测试先行：五模式表驱动用例——regex 命名分组提取、KV 多分隔符与引号内分隔符、delimiter 列名对齐、多条样本全部命中才通过。
- [x] 失败测试先行：解析引擎——加载校验（severity 越界拒绝加载）、dot-path 读写、`constants` 最后盖章、`unmapped` 收集、`time_formats` 失败记 warning 不写时间。
  - 延后：`extends` 继承与逐键覆盖（只有内置规则用得上，等 18 条规则一起做）；`type: int` 转换（真实样本里暂未出现需要强转的字段，等规则回归时按需加）；数组下标 `x[0]`（无规则需要逐元素映射，整值写入已足够）。
- [x] 失败测试先行：severity 归一——大小写/空白归一、未映射 → 0 + warning。值表由规则声明，中文档位在具体规则里配置。
- [x] 失败测试先行：`event_id` UUIDv5 确定性（同输入同输出、connector 维度隔离）。用原始字节而非归一化结构做指纹：少一次序列化，字节相同就是同一条事件。
- [ ] 内置解析规则 `internal/normalizer/rules/*.yaml` + `go:embed`；解析规则 schema 校验函数。**阻塞：等用户提供真实设备日志样本**——没有样本的规则按样本驱动校验必然失败，写出来的是假的。规则加载路径依赖第五组的 `mappings.spec`，放在第五组之后做。

### 第三组：通道

- [x] 失败测试先行（集成）：HTTP——token 允许/拒绝、413 超限、415 类型、429 限流、202 计数、Redis 故障拒绝。
- [x] HTTP 通道实现（集成测试见下方未完成项）：per-connector token、请求体/数组上限、Redis 限流、异步解析发布。
- [ ] 可信代理网段（app.trusted_proxy_cidrs）随 HTTP 通道一起落地：路由按 iam 的方式启用 X-Forwarded-For 解析并拒绝 0.0.0.0/0——骨架阶段删除了无消费方的死配置。
- [x] 失败测试先行（集成）：syslog——真实 UDP/TCP 端口收包、RFC6587 两种分帧、RFC3164/5424 识别、CEF 前缀路由、64KiB 截断。
- [x] syslog 通道实现（集成测试见下方未完成项）：按注册表绑定监听、周期刷新 + SIGHUP 热重载、UDP 无回错、TCP 解析失败仅计数。
- [x] 「发布成功才提交位移」：`processBatch` 注入提交动作后验证顺序（含变异检验：把提交提前会让测试失败）；
  earliest 起消费与真实 broker 下的重投语义仍待有 Kafka 实例时补集成用例。
- [x] Kafka 通道实现（集成测试见下方未完成项）：接入点驱动、独立消费组、手动位移提交。

### 第四组：发布与解析状态

- [x] 分区键保序：`partitionKey` 的白盒断言覆盖优先级（源地址 → 主机名 → 账号 → 事件标识）与回退行为，不需要 broker。
- [x] 发布器实现（集成测试见下方未完成项）：channel 背压、批量 500 条/2s、确定性 event_id。
- [x] 解析状态：失败事件照常发布到 `spx.ingest.event`，带 `metadata.parse.outcome=error` 与原因码数组；解析失败率指标（无独立隔离区 topic）。

### 第五组：sources 接入点注册表与管理 API

术语与数据模型见 [spec.md](spec.md) 的「术语表」与「数据模型（第五组）」。命名决定：**接入点 = `source`**；`connector` 一词保留给后续的厂商拉取适配器，两者不得混用。

#### 5.1 迁移与注册表加载

- [ ] 失败测试先行（集成）：迁移建表后，`inputs` 的 `CHECK` 约束拒绝非法组合——`http` 缺 `token_digest`、`syslog` 缺 `syslog_port`、`kafka` 缺 brokers/topic 三类都必须被数据库拒绝，而不是靠应用层判断。
- [x] 失败测试先行（集成）：`syslog_port` 部分唯一索引——两条 `syslog` 接入点抢同一端口时第二条插入失败。
- [x] 失败测试先行（集成）：加载器把 `inputs` 与 `mappings` 编译进注册表；`mapping_id` 为空时该接入点为通用接入（`class_uid=6003`，原文透传）；解析规则编译失败时该接入点加载失败并记录原因，不影响其他接入点。
- [x] 迁移 `ingest.inputs` 与 `ingest.mappings` 两张表（goose，对齐 iam 的 repository.Migrate 模式），每张表与每个业务列都写 `COMMENT ON`；落地 `cmd migrate` 命令。
- [x] `internal/source` 包替换现有 `internal/source`：`Entry`（原 `Entry`）、`Transport`（原 `Channel`）、`Lookup`（原 `Lookup`）、`Entry.Rule`（原 `Entry.Engine`）；`router.Channels` 改名 `router.Deps`；`input_id` 全面改为 `source_id`（事件 `metadata.spx`、消费组名、HTTP 路径参数）。
- [x] 启动时从数据库加载 + 周期刷新（默认 10s）+ `SIGHUP` 立即重载；数据库不可用时保持上次成功加载的结果并在 readiness 上报降级，不退回空表。

#### 5.2 管理 API

- [x] 失败测试先行（集成）：创建 `http` 接入点返回一次性明文 token，响应后再查列表不得再出现明文；创建 `syslog` 接入点返回端口；创建 `kafka` 接入点返回绑定。
- [x] 失败测试先行（集成）：`protocol` 创建后不可修改（PATCH 带 `protocol` 返回 400）；换 token 后旧 token 立即失效；换 `mapping_id` 后从下一条消息起生效。
- [x] 失败测试先行（集成）：删除仍被接入点引用的解析规则返回 409（仓储层已用 `ON DELETE RESTRICT` 证明）；删除接入点执行物理删除，其监听端口随热重载释放。
- [x] 管理路由 `/api/v1/ingest/inputs` 与 `/api/v1/ingest/mappings`（GET/POST/PATCH/DELETE）；路由注册在 `internal/router`，DTO 归 `internal/model`。**不新增权限点**（与第一组的全员可见决策一致）：只要求有效用户会话，不做细粒度授权；未配置会话守卫时不注册管理路由，避免暴露无鉴权写接口。
- [x] 向导样本验证：给定 5–10 条样本与候选规则，逐条跑解析并回报命中率与关键字段填充率；失败时提供两条出路——换解析规则，或创建通用接入（`class_uid=6003`）。通用接入后续可换成正式解析规则。
- [x] 解析规则校验复用 `normalizer.Compile` 的三层校验（结构/路径/class_uid/样本试跑）；校验失败返回字段级错误，不落库。

#### 5.3 验收

- [x] 端到端：页面建映射与接入点 → 用真令牌推送 → 从 `spx.ingest.event` 读回事件，
  断言 `metadata.spx.input_id`、`parse.outcome=ok`、`metadata.uid/version`、`type_uid=class_uid*100+activity_id`。
  syslog/CEF 的发送路径由通道测试覆盖，尚未纳入浏览器用例。
- [x] 停用接入点后其端口停止监听、HTTP 返回 401，重新启用后恢复：
  `TestReloadReleasesPortOfDisabledInput` 与 `TestDisabledInputRejectsDevicePush` 覆盖，无需重启进程。
## 代码审查修复（批次 2 完成后）

对解析与映射做过一轮 P0/P1/P2 审查（10 个探针验证 + 对照测试），以下问题已全部修复并有回归测试钉住：

- **P0**：event_id 只按内容指纹会吞掉内容相同的真实事件 → 改为（接入点, 接收序号, 字节）三元指纹；unmapped 明文承载凭证 → 敏感名单脱敏（[REDACTED]）。
- **P1**：无时区时间串按 UTC 解析导致时间线偏移 → 规则级 time.location；/health/ready 恒真 → Ready 钩子 + 503（依赖探活随批次补入）；channels 死配置 → 删除（端口绑定属 connectors 注册表）；产出缺 class_uid/severity_id/time 的伪 OCSF → class_uid 加载必填 + 引擎恒写级别与时间；常量与映射目标前缀冲突静默覆盖 → 加载拒绝；注册表一致性弱测试 → 真断言。
- **P2**：CEF 头部转义还原、JSON 数组尾随垃圾拒绝、错误信息指引 Split、json.Number 保数字精度（>2^53 不截断）、Modes 返回副本、删除未消费的 Server.IAM 与 serve 期 token 强制（管理 API 批次随路由启用）、JSON 10MiB 解码上限、纯空白输入全模式一致拒绝。
- 已知延后：\-race 本机无 gcc 跑不了（CI Linux runner 会跑）；64KiB/10MiB 边界与超长字段的规模测试随通道层一起做。

### 二轮审查（修复回归审查）

对一轮修复再做一轮探针审查，发现 4 个由修复本身引入的问题，已修复并有回归测试：

- **P1**：恒写保障静默覆盖 field_map 对 severity_id/time 的直接映射（探针：映射值 4 → 实际 0）→ 加载期拒绝这两个目标并指路（TimeSpec/SeveritySpec 是唯一声明方式）；常量路径保留——常量最后盖章，是固定级别源的唯一写法（测试钉住）。
- **P2**：值表键不做归一化，"HIGH" 永远匹配不到 "high" → Compile 时归一化一次 + 归一后冲突检测（迭代顺序不定，必须拒绝）。
- **P2（性能）**：isSensitiveKey 每次调用构造 Replacer（热路径按字段分配）→ 包级构造一次。
- **P3**：class_uid 显式 nil 通过编译 → 值非空校验（缺键与 nil 同判）。

### 持续化测试（语料 + 模糊）

- [x] 语料库 `internal/parser/testdata/corpus/`：六种变体（json/cef/kv/kv-colon/regex/delimiter-comma）+ syslog 三份（rfc5424/rfc3164/cef-over-syslog），走真实 `Split → Parse` 流程。
- [x] 语料测试 `TestCorpusParsesEverySample`（按变体表驱动）与 `TestCorpusArraySplitsPerElement`。
- [x] 原生模糊测试：`FuzzParseEveryMode`、`FuzzSplitNeverPanics`、`FuzzSplitFrames`、`FuzzFlattenNeverPanics`，语料即种子；公共性质为不 panic、零字段不成功、分帧有界。
- [x] 截断语义：`metadata.truncated` + `original_bytes`，且 `parse.outcome` 强制 error（原因码 `truncated`）——模糊与语料之外的第三条护栏。
- [ ] 从 Loghub / Azure Sentinel Sample Data 导入真实样本子集（需先确认各自许可并在文件头注明来源）。
- [ ] 在 CI 增加定时模糊测试任务（夜间跑 5 分钟，发现新语料即提 issue）。

## 验证入口

```sh
go run ./src/apps/ingest/cmd check-config --config src/apps/ingest/config.yaml
go test ./src/apps/ingest/...
go test -tags=integration ./src/apps/ingest/...   # 需 SPX_TEST_POSTGRESQL_URL/SPX_TEST_REDIS_URL + Kafka（--docker）
pnpm catalogs:check
make build
gofmt -l src/
go vet ./src/...
```

集成测试需要 Kafka：`--docker` 模式扩展测试脚本创建临时 Kafka（KRaft 单节点）容器，与既有 PG/Redis 隔离容器同生命周期管理；仅清理本次创建的资源。

界面按 [prototype.html](prototype.html) 实施，视觉以 DESIGN.md 为准。

浏览器/接口实测项：HTTP 通道用真实 token 推送样本告警，观察 `spx.ingest.event` 收到 OCSF 事件、`event_id` 确定性、限流触发 429；syslog 用 `logger`/`nc` 向绑定端口发 RFC5424 与 CEF 样本，核对发布结果。

## 验收证据

实施后在此记录。未完成前不得标记完成。

## 风险与约束

- Kafka 是第一版唯一缓冲层：`spx.ingest.event` 保留期即重放窗口，容量规划必须显式给出（部署文档），不可默认无限期。
- `ubyte-source/go-cef` 要求 Go 1.25+，仓库 1.27.3 满足；升级 Go 时注意其兼容线。
- syslog UDP 端口 <1024 需要特权或 `cap_net_bind_service`，文档写明推荐 ≥1024 的端口段。
- 18 家内置解析规则中 10 家国产厂商格式无公开规范，样本依赖真实设备日志；首版允许部分解析规则标记 `experimental`，解析失败率暴露映射质量。
- 客户现场已有的 syslog 转发链路（rsyslog 中继）会把来源 IP 变成中继 IP——端口绑定不受影响，但文档必须写明不要依赖源 IP 做归属。
- 本计划不引入 ClickHouse 依赖；correlator 计划评审时再定存储写入细节，避免两个计划互相阻塞。

## 性能证据（本机实测，AMD Ryzen 22 逻辑核，benchtime 3s）

| 基准 | ns/op | 折算吞吐（单核） | 分配 |
|---|---|---|---|
| `BenchmarkIngestHTTP`（单条事件，HTTP→鉴权→解析→入队） | 7,498 | **约 133,000 事件/秒** | 13.2 kB / 112 次 |
| `BenchmarkIngestHTTPBatch100`（单请求 100 条） | 495,549 | 约 202,000 事件/秒（4,955 ns/条） | 529 kB / 7,500 次 |
| `BenchmarkApplyCEF`（解析+归一化） | 3,538 | 约 283,000 事件/秒 | 4.1 kB / 52 次 |
| `BenchmarkApplyJSON`（解析+归一化） | 2,944 | 约 340,000 事件/秒 | 2.9 kB / 33 次 |

说明：

- 受理链路是**异步**的：上表测的是"请求被受理并进入流水线"的延迟，发布吞吐由 Kafka 侧与 `spx_ingest_published_total` 回答。
- 5 万 EPS 的容量核算：单核 133,000 EPS → **约 0.38 核**（含 HTTP 开销），解析层本身约 0.18–0.27 核。
- 批量推送显著降低每事件成本（7,498 → 4,955 ns，约 -34%）：HTTP 与鉴权是固定开销，设备端应尽量批量发送。
## 实施状态（本轮核对）

仍开放：

| 条目 | 原因 |
|---|---|
| 内置厂商解析规则 | 阻塞：需要真实设备日志样本（每厂商 5–10 条） |
| 可信代理网段（`trusted_proxy_cidrs`） | 不适用：ingest 目前不记录连接来源地址，限流按接入点而非按 IP；现在加这个键会重新引入无消费方的死配置 |
| Kafka 消费集成测试（earliest、提交位移语义） | 需要 Kafka 实例 |
| 分区键保序测试 | 需要 Kafka 实例；可先把分区键选择抽成纯函数再测 |
| Loghub / Azure Sentinel 样本导入 | 与厂商规则同一阻塞源 |
| CI 夜间模糊测试 | 需要语料库 |
