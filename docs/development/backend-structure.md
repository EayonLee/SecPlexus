# 后端工程结构与命名规范

本规范适用于 `src/apps/` 下所有 Go 模块（当前 `iam`、`console`、`ingest`，后续模块同样适用）以及
`src/packages/go` 的共享代码。目标是让新增模块有固定位置、固定依赖方向、固定命名，
评审时不需要重新讨论"代码该放哪儿"。

依据见文末[依据](#依据)，主要参考 Go 官方模块布局文档与大型 Go 项目（Kubernetes、
Prometheus、Grafana、moby、Terraform、Thanos）的目录实践。

## 1. 仓库级布局

```text
src/
  apps/<module>/            模块拥有服务入口，可按实际任务启动独立进程
    cmd/                    进程入口：参数解析、配置加载、选择命令
    internal/               模块私有实现，Go 工具链限制其父目录树之外的包导入
    schema/                 模块拥有的版本化数据契约、来源及生成入口
    migrations/             模块拥有的版本化 DDL 与 embed 声明
    config.yaml             模块配置（唯一默认值来源）
    README.md               业务与技术说明、接口契约
  packages/go/<pkg>/        真实跨模块复用的代码（logging、result、httpx、iamclient…）
scripts/                    仓库级工具：启动、构建、迁移检查、测试编排
docs/                       设计与开发规范
deploy/                     部署描述
```

规则：

- `src/apps` 之间不互相 import；跨模块协作走 HTTP + `src/packages/go/*client`。
- 只有**已被两个以上模块使用**的代码才允许进 `src/packages`；单模块用的东西留在
  `internal`。提前抽象比重复更贵。
- 不新增顶层 `pkg/`；私有性由 `internal` 表达，复用性由 `src/packages` 表达。
- 生成文件由脚本产出并在文件头标注，禁止手改。
- 仓储文件按持久化对象或业务职责命名。调用边界独立时可建子包，包名使用对象名，例如 Ingest 的 `repository/event`。模块使用多种数据库时，在 `migrations/` 下按数据库划分版本化文件，各工具显式读取对应目录。

## 2. 模块内分层

```text
internal/
  bootstrap/               依赖装配、启动与停止。把运行期工作交给其业务拥有者
  config/                  配置加载与校验
  router/                  注册路由、声明权限、挂载中间件
    middleware/            模块专有的会话、安全、请求边界处理
  handler/                 绑定输入、调用用例、映射 HTTP 结果
  model/                   对外 HTTP 请求与响应结构
  service/                 用例、业务规则及跨资源事务编排
  connection/              模块内复用的协议连接选项、认证及转换
  enum/                    模块拥有的封闭取值及类型常量
  repository/              数据读写、事务、命名 SQL 与生成的查询
  testutil/                多个测试包共用的资源装配与清理
```

这四个模块根目录和十个内部基础目录是项目约定，按实际职责启用。模块根还放 `config.yaml` 与 `README.md`。无自有数据契约或表的模块无需建立对应空目录。共用 HTTP 中间件由 `src/packages/go/httpx/middleware` 拥有。

HTTP 调用通常沿 router → handler → service → repository。bootstrap 装配依赖，后台任务和 CLI 也可以直接调用用例。简单的探针或上下文响应可以在入口直接完成。模型、枚举和可复用的业务值规则保持小而独立。包的父子目录只表达归属，导入方向由真正的调用关系决定。

当一个业务能力有独立生命周期（如 Ingest 的事件写入器），或多个层需要同一套独立规则（如 IAM 的账号值规则），可使用具名业务包。新增一级业务包时，在模块 README 的实现结构处写明职责、实际调用方和单独建包的原因。优先沿用已有业务边界。

禁止：

- handler 里直接写 SQL，或 repository 返回 HTTP 结构。
- service 依赖 `*gin.Context`；它只接受 typed 值（`context.Context` + 值对象）。
- service 依赖 `internal/model`（HTTP DTO）。用例输入随所属资源放在 service 包内，
  字段已解析成领域取值（例如 `enum.UserStatus`）；handler 负责绑定 DTO 并映射到用例输入。
  这样换一种入口（CLI、消息队列）不需要改业务代码，测试也不必构造 HTTP 结构。
- 跨越两个模块访问对方的 `internal`。
- 为"将来可能复用"提前抽包、提前加接口。

目录随职责启用。无自有存储的服务使用各自的 HTTP DTO、处理器和业务逻辑，不需要仓储及迁移目录。消费与发布由业务流程包拥有，协议和认证选项转换可由 `connection/<protocol>` 共享。`config` 读取并校验环境与文件配置，`bootstrap` 组装、探活和关闭连接。共享 Redis 客户端使用 `src/packages/go/redis`，各模块按业务命名和维护 Redis 键、TTL、限流或会话语义，记录连接、失败处理与恢复方式。

### Gin 路由与 HTTP 边界

- 每个 HTTP 服务使用一个原生 `gin.Engine`，从 `httpx/middleware.NewEngine` 取得公共请求日志、恢复、安全响应头及 404/405。`router.Handler` 只装配路由和中间件，构建服务依赖归 `bootstrap`。
- 用模块前缀和业务资源分组，按相同鉴权和输入边界挂组级中间件。有独立权限、审计或尺寸限制的操作在路由上明确声明。设备推送、用户管理、服务凭证接口和探针各自配置边界。
- 小型路由表集中在 `routes.go`。路由较多时，`routes.go` 注册探针、声明模块前缀、创建业务组并装配组级中间件；按业务在各自文件登记组内路由和操作权限。例如 Ingest 的接入点在 `inputs.go`，解析规则在 `parsing_rules.go`，事件字段目录在 `event_schema.go`。
- 使用 Gin 的 `ShouldBindUri`、`ShouldBindQuery` 和适用的 JSON 绑定，失败经项目响应协议返回。流式接口用 Gin SSE 与显式刷新，保留取消、重新鉴权和断开语义。流式响应及设备报文各自声明适用的超时和大小预算。可信代理在读取客户端地址的入口显式配置。
- 新服务接入现有构建、配置检查、启动和适用测试。路由表、允许与拒绝、响应契约及资源释放用测试验证。语言惯例依据 Go 的私有包布局，业务分组与独立中间件依据 Gin 的原生能力。[Go 项目布局](https://go.dev/doc/modules/layout) · [Gin 路由分组](https://gin-gonic.com/en/docs/routing/grouping-routes/) · [Gin 模型绑定](https://gin-gonic.com/en/docs/binding/binding-and-validation/)
- Go lint 检查路由包直接导入数据库、Redis 或 Kafka 驱动，以及仓储、用例、规则执行、流水线和事件写入器导入 Gin。新 Go 服务沿用同一检查入口。[depguard 配置](https://golangci-lint.run/docs/linters/configuration/#depguard)

## 3. 命名

### 安全领域术语与来源

此约定适用于 Go、Web、配置、数据库和文档。为一个安全概念命名时，先确定它代表的对象、处理阶段、生产者和消费者，再选择英文术语与中文展示名。

| 命名对象 | 评审依据与例子 |
|---|---|
| 事件实体、标准属性与枚举 | 以项目锁定版本的规范、类、对象和字典为准，连同方向、基数、单位、条件和枚举作用域核对。标准路径保持原拼写，如 `src_endpoint.ip`；区分原始来源值、归一化值、诊断状态及已校验 Event。稳定编码与翻译分开。 |
| 模块、API、配置与消息 | 名称能说明所属能力及对象；同一概念跨 API、配置、topic、数据库和 UI 复用已公布的词汇，依载体使用已有拼写约定，如模块 `ingest` 对应环境前缀 `SPX_INGEST_`。不同协议或单位应明确区分。外部可见名称的调整需盘点调用方、规则、存储和版本迁移。 |
| 包、文件、类型、函数与变量 | 用实际职责和语言惯例选词。文件按业务职责命名，变量标明容易混淆的来源、方向、单位或阶段。以调用者看到的完整限定名判断含义，例如 `normalizer.Result` 表示内部归一化结果。私有局部标识符沿用已确定的术语。 |
| 中文名与释义 | 中文名用于识别，业务释义说明该值测量什么以及怎样解释。两者随同版字段目录发布。以“严重度编码”和“严重度标签”区分 `severity_id` 与 `severity`；模型、检索和存储均引用稳定路径。 |

引入新的公开业务术语或改变既有语义时，在所属 spec 或模块 README 记录英文名、中文名、含义、适用范围和依据。按证据区分三种情形：

1. **标准规定。** 引用采用版本的规范、字段字典或协议定义，定位到相应类或条目。字段同名但适用对象不同时，须说明差异。
2. **行业惯例。** 优先核对官方厂商文档、公开源码或有明确定义的论文。记录术语在来源中的具体用途以及本平台的对应关系。博客和搜索结果可用于寻找原始资料；单个项目的私有类型名只证明该项目采用了这种写法。
3. **平台约定。** 标准未定义的模块名、配置键、内部类型和物理别名，由拥有者依照职责与语言惯例命名。记录可能被理解为行业实体的关键区别；只影响局部可读性的变量沿用普通代码评审。

可自动验证的路径、枚举、类型、单位和目录覆盖由契约测试核对。术语是否准确表达业务由领域评审判断。依据见[Event 命名实例](../design/architecture/event-schema-research.md#归一化结果的命名依据)。

### 按业务资源拆分

维护已有业务时，先从它的路由找到处理器、用例、仓储、命名 SQL 和测试。各层沿用同一个资源名。例如解析规则的路由和处理器都叫 `parsing_rules.go`；规则修订有独立的读写操作，归入 `parsing_rule_revisions.go`。列表、分页、管理权限可以由多个资源共用，仅凭这些共同点不足以将不同资源的业务代码放进同一个 `management_lists.go`。

同一资源的相关操作先放在同包同文件。出现能独立命名的职责时，在原包内按“资源 + 职责”拆文件，例如规则校验用 `parsing_rule_validation.go`。只有职责有独立调用方、依赖方向清晰时才拆包。评审时从一条实际操作走到它的测试，核对沿途的文件名和方法名能否说明操作的是哪个对象、做了什么。

### 文件、子包与工具归属

| 遇到的情况 | 放置方法 |
|---|---|
| 一个资源有多种操作 | 先在当前包按资源分文件，如 `handler/parsing_rules.go`。同一资源出现独立职责后用 `<resource>_<responsibility>.go`，如 `parsing_rule_revisions.go`。集合路由可用复数，复合名用资源单数作定语。 |
| 同一业务在一层已有多组行为 | `handler`、`model`、`service`、`repository` 可分别按资源建子包。调用方能用一组清晰的操作访问该包且依赖无环时再拆。包名已说明对象时，内部用 `save.go`、`revision.go` 等职责名。其他层可继续用原文件。 |
| 业务输入与存储结构相似 | HTTP DTO 属于 model，用例入参放到所属 service 文件，数据库行随 repository 或 sqlc 生成物。用角色和含义区分命名，例如 `ExpectedVersion` 表达并发写入的前提。 |
| 单一用途的辅助函数或测试 | 辅助函数贴近其调用者；测试通常用同名 `*_test.go`，实库用 `*_integration_test.go`。同包夹具仍可放测试文件；只有跨包共用的测试装配进入 `testutil`。 |
| 工程工具或生成器 | 全仓编排放 `scripts/`；模块运维命令从 `cmd/` 暴露；专用的契约生成器与源契约放 `schema/`。复用的运行时代码按具体能力命名；避免 `utils` 或 `common` 收纳无关职责。 |

### Go 标识符

| 对象 | 规则 |
|---|---|
| 包 | 小写单数、无下划线、不用 `util`/`common`/`helpers` | 
| 文件 | 按职责命名，不用 `helpers.go`；同一职责可拆 `<topic>_queries.go` |
| 类型 | 名词；接口按调用方需要的行为命名，单方法接口适合用 `-er`，如 `Reader` |
| 函数 | 动词开头；`Create`/`Update`/`Delete`/`Resolve`/`Sync` 表达副作用 |
| 参数/变量 | 表达含义而非类型；`userID` 而不是 `id2` |
| 错误 | 哨兵错误 `ErrXxx`；包装用 `%w` 并说明上下文 |
| 常量 | `PascalCase`；封闭取值集中在 `internal/enum` |
| 测试 | `Test<行为>`，子测试用用户可观察的行为描述 |

禁止缩写堆叠（`usrMgr`、`prmSvc`）。名字长度随作用域增大而增加；三行的循环变量可以是 `i`，
包级导出名必须自解释。

## 4. 错误与边界

- 边界解析一次：HTTP 绑定在 `middleware`/`httpx` 完成，内部只接收 typed 值。
- 哨兵错误跨层传递，映射集中在一处（`handler.writeError`），不层层重复 `if err != nil { log } `。
- 不吞错：要么返回，要么记录并转换；不允许"记录后继续成功"。
- IAM 跨资源用例在 service 调用 Store.Transaction，并向各仓储操作传入同一事务。Ingest 接入或规则的单次修改由 AdminStore 在同一个 PostgreSQL 事务内提交业务数据和审计 outbox。查询由 sqlc 生成（见 [数据访问规范](data-access.md)）。
- 幂等：启动同步、迁移、维护命令重复执行后状态一致。

## 5. 日志与审计

- 结构化 `slog`，经 `logging.From(ctx)`；事件名 `<domain>.<subject>.<outcome>`。
- 消息用**简单英文短句**（见 `AGENTS.md` 的 Logging 段）：`Could not save session`、
  `Permission check denied`。禁止长难词与中文混排。
- 一个结果只在一个拥有该结果的层记录一次。
- 安全事实写 `audit_events`，日志只做诊断；二者不互相替代。

## 6. 死代码与可维护性

- 没有调用方的函数、类型、常量立即删除，不"留着以后用"。
- 重复实现同一语义的辅助函数（例如两个读内置角色 ID 的函数）合并为一个。
- 提交前运行 `gofmt`、`go vet`、`make test`；新增行为先写失败测试。
- 按职责变化、错误处理边界和可读性拆函数；行数和嵌套深度可提示复查，拆出的方法应能用业务动作命名。

## 7. 并发、性能与可靠性

- 连接池每模块独立、有上限；慢查询必须有索引与超时。
- 事务内短小、固定加锁顺序；跨行不变量用 advisory lock 或唯一索引保证。
- 后台任务（清理、同步）必须可重入、可中断、分批处理。
- 外部调用设置超时；重试只用于幂等操作，并带退避上限。

## 8. 新增模块检查清单

- [ ] 模块包含 `cmd/`、`internal/`、`config.yaml` 和 `README.md`；拥有事件等版本化数据契约时有 `schema/`，拥有数据库结构时有 `migrations/`
- [ ] 路由在 `internal/router`，每条路由声明认证方式
- [ ] 分层与依赖方向符合第 2 节
- [ ] 表结构与迁移符合[数据库设计规范](database-design.md)
- [ ] 关键日志事件与审计动作齐全，消息是简单英文
- [ ] 无死代码、无重复实现、无手改生成文件
- [ ] `make test`、`make build` 通过；集成测试使用自有资源

## 依据

- [Mattermost 服务端](https://docs.mattermost.com/developers/contribute/more-info/server) 的 API、业务与存储分层和[频道用例](https://github.com/mattermost/mattermost/blob/bb899772282ba447d6c96b6c49045ca0f7ffba21/server/channels/app/channel.go)展示了沿业务名称跨层定位的方法。
- [Harbor 项目控制器](https://github.com/goharbor/harbor/blob/3cc8b5c161d34de16b27c17d1b2fc4bc5a7a046f/src/controller/project/controller.go)和[项目存储](https://github.com/goharbor/harbor/blob/3cc8b5c161d34de16b27c17d1b2fc4bc5a7a046f/src/pkg/project/dao/dao.go)展示了按实际业务拆子包。[Go 包命名](https://go.dev/blog/package-names)解释了包名与导出名如何配合。

- [Organizing a Go module（Go 官方）](https://go.dev/doc/modules/layout)：`cmd`/`internal` 的官方解释。
- [golang-standards/project-layout](https://github.com/golang-standards/project-layout)：`internal` 由编译器强制私有、
  `pkg` 仅用于确实可复用的代码；并明确该布局不是官方标准，需按项目规模裁剪。
- [Effective Go — Names](https://go.dev/doc/effective_go#names)：命名长度与作用域的关系。
- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments)：错误包装、接口位置、包命名。
- [Kubernetes logging conventions](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-instrumentation/logging.md)：
  结构化日志、消息风格、库不自行记录错误。
- [Prometheus](https://github.com/prometheus/prometheus/tree/main/cmd)、[Grafana](https://github.com/grafana/grafana/tree/main/pkg)、
  [Thanos](https://github.com/thanos-io/thanos/tree/main/cmd)：`cmd/` + `internal/`/`pkg/` 的真实大型布局。
