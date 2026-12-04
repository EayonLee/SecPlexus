# 后端工程结构与命名规范

所有后端模块使用共同的业务术语、HTTP 与存储约定。按应用的语言组织包、模块、任务与测试。开发入口见[开发指南](README.md)，生产行为与诊断见所属应用的 README。

## 1. 仓库级布局

```text
src/
  apps/<module>/            模块拥有服务入口，可按实际任务启动独立进程
    Dockerfile              模块镜像定义
    migrations/             模块拥有的版本化 DDL
    config.yaml             模块配置（唯一默认值来源）
    README.md               业务与技术说明、接口契约
  packages/contracts/       无语言依赖的平台公共契约
  packages/go/<pkg>/        Go 共享实现
  packages/rust/<crate>/    Rust 共享实现
scripts/                    仓库级工具：启动、构建、迁移检查、测试编排
docs/                       设计与开发规范
deploy/                     部署描述
```

规则：

- 跨应用通过版本化 HTTP 或消息契约协作，客户代码使用对应的共享客户端。
- 业务能力留在所属应用。公共目录接纳已有消费端的平台契约、跨应用复用或有独立接口的公共引擎。
- Go 依赖边界用 `internal`，Rust 用 Cargo crate 与模块可见性。共享代码归 `src/packages`。
- 生成文件由脚本产出并在文件头标注，禁止手改。
- 仓储文件按持久化对象或业务职责命名。调用边界独立时可建子包，包名使用对象名，例如 IAM 的用户和审计仓储。模块使用多种数据库时，在 `migrations/` 下按数据库划分版本化文件，各工具显式读取对应目录。

## 2. 模块内组织

### Go 应用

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

上述目录应用于 Go 服务。Ingest 使用根 Cargo 工作区，工程和数据边界见 [Ingest](../../src/apps/ingest/README.md#rust-开发)。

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
- 小型路由表集中在 `routes.go`。路由较多时，`routes.go` 注册探针、声明模块前缀、创建业务组并装配组级中间件；按业务在各自文件登记组内路由和操作权限。例如 IAM 的用户与角色路由分别归各自业务文件。
- 使用 Gin 的 `ShouldBindUri`、`ShouldBindQuery` 和适用的 JSON 绑定，失败经项目响应协议返回。流式接口用 Gin SSE 与显式刷新，保留取消、重新鉴权和断开语义。流式响应及设备报文各自声明适用的超时和大小预算。可信代理在读取客户端地址的入口显式配置。
- 新服务接入现有构建、配置检查、启动和适用测试。路由表、允许与拒绝、响应契约及资源释放用测试验证。语言惯例依据 Go 的私有包布局，业务分组与独立中间件依据 Gin 的原生能力。[Go 项目布局](https://go.dev/doc/modules/layout) · [Gin 路由分组](https://gin-gonic.com/en/docs/routing/grouping-routes/) · [Gin 模型绑定](https://gin-gonic.com/en/docs/binding/binding-and-validation/)
- Go lint 检查路由包直接导入数据库、Redis 或 Kafka 驱动，以及仓储、用例、规则执行、流水线和事件写入器导入 Gin。新 Go 服务沿用同一检查入口。[depguard 配置](https://golangci-lint.run/docs/linters/configuration/#depguard)

### Rust 应用

Cargo 工作区统一锁文件与工具链。Rust 文件名用 `snake_case`，共享 crate 的目录与包名用 `kebab-case`。按业务资源就近组织路由、DTO、查询和测试，拆分时以实际所有权、调用方向与维护入口为准。策略常量随业务所有者，跨语言标识由同一目录派生。[Cargo 包布局](https://doc.rust-lang.org/cargo/guide/project-layout.html) · [共享契约](../../src/packages/README.md#跨语言契约)

Rust 应用从 `src/main.rs` 进入。有独立运行角色时把装配、就绪与关闭放在 `startup/`，后台任务由实际业务模块拥有并跟踪。用 Axum 路由组声明资源和权限，通过 Tower 处理中间件。按职责查领域模块，例如 Ingest 的 `sources/`、`parsing_rules/`、`events.rs`、`archive.rs`。在 `repository/` 找存储操作，保留 SQLx 原生事务与原生驱动类型。

使用 `pub(crate)`、`pub(super)` 和私有模块控制可见范围，应用入口与真实调用者通过小型公开面接入。用 `//!` 说明模块所有权和入口，用 `///` 说明公共 API 的值域、单位、生命周期和失败语义。 [Rust 文档惯例](https://rust-lang.github.io/api-guidelines/documentation.html) · [生产项目对照](../plans/vrl-parsing-rules/rust-upstream-review.md)

## 3. 命名

### 安全领域术语与来源

此约定适用于 Go、Rust、Web、配置、数据库和文档。先确定对象、处理阶段、生产者与消费者，再选择英文标识和中文展示名。跨层沿用业务词根和计量单位。

| 标识 | 共同语义 |
| --- | --- |
| `input`、`input_id` | 数据接入及其 ID。输入来自设备或外部 Kafka。运行时的 source 指负责监听或消费的协议任务。 |
| `parsing_rule`、`parsing_rule_id`、`version` | 解析规则、其 ID 及规则版本。接入自身的配置修订是 `revision`。 |
| `class_uid`、`activity_id`、`type_uid` | OCSF 事件类 ID、类内活动 ID、事件类型 ID。字段路径和编码按锁定的标准保存。 |
| `time`、`event_time`、`received_at` | OCSF 事件时间、同一语义的 ClickHouse 列、平台接收时间。Unix 毫秒变量带 `_ms`。 |
| `audit_event`、`audit_outbox` | IAM 审计事实及 Ingest 待投递出箱。使用同一事件标识做因重试产生的去重。 |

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

维护已有业务时，先从它的路由找到处理器、用例、仓储、命名 SQL 和测试。各层沿用同一个资源名。例如解析规则的路由和处理器都叫 `parsing_rules.go`；规则试算独立放在 `parsing_rule_validation.go`。列表、分页、管理权限可以由多个资源共用，仅凭这些共同点不足以将不同资源的业务代码放进同一个 `management_lists.go`。

同一资源的相关操作先放在同包同文件。出现能独立命名的职责时，在原包内按“资源 + 职责”拆文件，例如规则校验用 `parsing_rule_validation.go`。只有职责有独立调用方、依赖方向清晰时才拆包。评审时从一条实际操作走到它的测试，核对沿途的文件名和方法名能否说明操作的是哪个对象、做了什么。

### 文件、子包与工具归属

| 遇到的情况 | 放置方法 |
|---|---|
| 一个资源有多种操作 | 先在当前包按资源分文件，如 `handler/parsing_rules.go`。同一资源出现独立职责后用 `<resource>_<responsibility>.go`，如 `parsing_rule_validation.go`。集合路由可用复数，复合名用资源单数作定语。 |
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
- IAM 跨资源用例在 service 调用 Store.Transaction，并向各仓储操作传入同一事务。IAM 的静态查询由 sqlc 生成。Ingest 通过 SQLx 事务提交接入或规则与审计 outbox（见 [数据访问规范](data-access.md)）。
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
