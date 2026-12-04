# 数据访问规范

先确定数据所有者、查询热路径和写入确认边界，再选择存储。数据库列、消息和 HTTP 字段跟随各自的权威契约。Ingest 归档和 IAM 事务是当前的两个实现示例。

## 存储职责

| 存储 | 存什么 | 访问方式 | 迁移 |
|---|---|---|---|
| PostgreSQL / IAM | 用户、角色、会话和审计 | `sqlc` 编译模块的 `internal/repository/queries/*.sql` | `goose`，账本 `iam.goose_db_version` |
| PostgreSQL / Ingest | 数据接入、解析规则、外部 Kafka 位点快照和审计出箱 | SQLx 类型化绑定、事务和静态查询 | SQLx，账本 `public.spx_ingest_migrations` |
| ClickHouse | 标准事件按事件 ID 和时间范围回查，原字节按接入、接收时间、来源记录 ID 单独读取 | [Ingest 事件仓储](../../src/apps/ingest/src/repository/event_store.rs)通过官方 Rust 客户端，以类型化 RowBinary 同步批量写入 | `migrate-event-store` 应用[版本化 DDL](../../src/apps/ingest/migrations/clickhouse)，校验实表后在 `event_schema_migrations` 登记版本与校验和 |

## 共同边界

- 查询和行结构由实际拥有数据的应用维护，API 层组装响应。输入用绑定参数，动态标识符来自封闭集合。复杂查询明确列名及单位，新增过滤或排序一起验证查询计划。
- 事务由需要保证不变量的操作持有。业务写入和审计记录或审计出箱一起提交。跨进程的 Kafka 交付和 IAM 投递使用确认、重试与稳定 ID。
- 迁移后在真实隔离数据库验证行为与生成漂移。Go 核对 sqlc 输出，Rust 核对 SQLx 离线元数据。不同语言使用数据库驱动的原生事务和取消机制。

## Go 服务的 PostgreSQL 规则

1. SQL 只写在模块的 `internal/repository/queries/*.sql`，具名：`-- name: <Verb><Noun> :one|:many|:exec`；Go 里不拼 SQL 片段（含 `LIMIT/OFFSET`、`WHERE` 组合）。
2. 动态过滤只能用静态 SQL + 可空参数（`sqlc.narg` 形式），禁止按条件拼接子句。
3. `repository` 只返回类型化结构；**HTTP 字段名只允许出现在 `internal/model`**，禁止在 SQL 里用 `jsonb_build_object` 生成响应体。
4. 分页二选一并写注释：有界管理列表用 offset + 窗口计数；增长型数据（审计、告警）用 keyset 游标。
5. 关联聚合优先「一次批量查询 + Go 分组」，禁止 N+1，也禁止在 SQL 里产出 API JSON。
6. 生成代码入库且必须与 `.sql` 同步，CI 用 `sqlc diff` 拦截漂移。
7. 用例依赖完成操作所需的仓储能力。跨资源写入由用例协调事务；单个仓储操作需要原子提交多条记录时，由仓储管理事务。具体调用见下文的[两条业务写入路径](#两条业务写入路径)。
8. 表结构变更走前进迁移，每表每业务列必须有 `COMMENT ON`；封闭取值集用 `CHECK` + `internal/enum` 常量。

## Rust Ingest 的 PostgreSQL 实现

Ingest 通过 `spx-connections` 打开 SQLx 池。仓储按业务资源引用较长的 `sql/queries/<resource>/<operation>_<object>.sql`。稳定查询用 SQLx 文件宏校验参数和列类型，列名、`RETURNING` 和绑定参数均显式列出。短单语句用就地 `query!`。动态查询用绑定参数，连接探针和固定事务命令可内联。锁和事务由操作的所有者维护。查询变更后在隔离库迁移并更新 `.sqlx`，CI 用同一 PostgreSQL 基线校验元数据。[Ingest SQL 入口](../../src/apps/ingest/README.md#postgresql-查询) · [SQLx CLI 0.9.1](https://github.com/transact-rs/sqlx/tree/v0.9.1/sqlx-cli#enable-building-in-offline-mode-with-query)

## IAM 的 PostgreSQL 实现

1. **生成的查询与调用方共用同一连接或事务**：`repository.DB` 是生成的 `DBTX` 接口，
   `*sql.DB`（根池）与 `*sql.Tx`（事务）都满足它；`Store.Transaction` 把事务句柄下传给每个仓库函数。
   集成测试 `TestGeneratedQueriesShareTheCallerTransaction` 用回滚可见性验证两者是同一条连接。
2. **依赖事务范围的锁操作必须显式校验**：`LockUsers`、`LockManagement` 通过 `requireTransaction`
   拒绝自动提交会话——否则锁会立即释放，静默失效比报错危险。
3. **数组参数用 jsonb 展开**：`jsonb_array_elements_text(sqlc.arg('x')::jsonb)`，由 `textArray`/`uuidArray`
   编码。生成代码用 `database/sql` 参数，数组绑定会引入 `lib/pq` 这套第二驱动；
   `jsonb` 展开保持单一驱动，代价是数组语义由 SQL 侧解释。
4. **封闭取值列映射到 `internal/enum`**：`sqlc.yaml` 用 column override 把 `permissions.status`、
   `permissions.risk_level` 生成为 `enum.PermissionStatus`/`enum.RiskLevel`，编译期即受约束，
   包装层不再做字符串转换。新增封闭取值列时照此添加。

## 共享的 sqlc 检查

1. **生成物禁止手改**：`sqlcgen/` 只由 `make sqlc` 产生，CI 用 `make sqlc-check`（`sqlc diff`）拦截漂移。
2. **查询在真实库上 PREPARE 过**：`make sqlc-vet` 跑 `sqlc/db-prepare`——脚本自建临时库、应用全部迁移、
   把每条生成查询 PREPARE 一次再删库。静态分析看不见的类型与转换问题只有这一步能发现，CI 每次 PR 都跑。

## ClickHouse 规则

1. 查询必须带时间范围与 `LIMIT`，禁止无界扫描；聚合优先用物化视图预聚合，不要每次全量。
2. 写入采用有条数、字节和期限上限的批次。Ingest 使用类型化 RowBinary 批量写入，确认后提交消费位移。重放沿用已发布事件的同一排序键，精确查询覆盖后台合并前的重复记录。[ClickHouse 批量写入](https://clickhouse.com/docs/optimize/bulk-inserts)
3. 只追加不更新；需要「当前状态」的数据放 PostgreSQL。
4. 建表按保留期和实际查询明确分区、排序键。Ingest 的 [Event 表](../plans/event-contract/storage.md) 按 UTC 事件发生月分区并永久保留，以事件类、发生时间及事件 ID 排序。变更字段时核对权威目录、物理投影与实际表结构，目标负载下验证扫描量和合并能力。
5. 跨存储查询由用例组合。使用 PostgreSQL 查询实体及时间窗，再按边界查 ClickHouse 事件。
6. 事件仓储返回存储结果，API 根据业务契约组装响应。

## 换库预案（PostgreSQL 之外）

当前支持 PostgreSQL。评估其他数据库时，应从模块迁移和所属 SQL 文件盘点实际使用的方言特性，重点复验时区与区间、JSON、分页、锁、事务内授权和审计约束。移植完成需通过相同的迁移、并发和恢复测试。

## 两条业务写入路径

- **Ingest 绑定解析规则。** SQLx 事务复核规则版本、更新接入并写入审计 outbox，冲突时回滚。[Ingest 接入仓储](../../src/apps/ingest/src/repository/inputs.rs)
- **IAM 全量替换用户角色。** `service.ReplaceUserRoles` 通过模块的 `Store.Transaction` 协调事务，向授权检查、角色关系更新和审计写入传入同一事务句柄。[角色用例](../../src/apps/iam/internal/service/roles.go) · [事务装配](../../src/apps/iam/internal/service/service.go)
