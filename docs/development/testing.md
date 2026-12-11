# 测试分层与用例维护

| 目标 | 入口 |
| --- | --- |
| 开发中验证规则与模型 | `make test` 和所属应用的测试命令 |
| 验证数据库、消息及接口契约 | `make integration ARGS="--clickhouse"`，或按模块 README 运行指定隔离组件测试 |
| 验证用户旅程与权限 | Web 的 Playwright，用同源入口和真实后端 |
| 验证吞吐、延迟、资源和恢复 | 发布模式微基准、目标环境长稳及故障演练，按[容量规范](../plans/event-contract/performance.md)分别记结果 |

## 改动类型与必需测试层

下表是判定依据，不是建议。新增或修改功能时按第一列找到对应行，逐项满足「必须具备」，不得以其他层替代。表中没有的行按最接近的类别判断；无法判断时提升一层，不要降级。

| 改动类型 | 必须具备 | 不需要 |
|---|---|---|
| 纯函数、校验、状态转换、配置解析优先级 | 单元测试，表驱动覆盖边界与非法输入 | 集成、E2E |
| HTTP 路由新增或权限语义变更 | 集成测试：真实路由、真实服务、真实数据库，覆盖允许与拒绝两侧 | 为每个字段做 E2E |
| 数据库迁移、事务、外键、并发不变量 | 集成测试：真实 PG，含迁移前后状态与失败回滚 | Mock 数据库「证明」事务正确 |
| 跨服务认证、服务凭证、会话持久化 | 集成测试：真实组件契约 | 单元测试断言 Mock 返回值 |
| 用户可见核心旅程、访问边界 | E2E：真实浏览器与真实后端 | 逐按钮、逐字段穷举 |
| 前端展示逻辑、回落顺序、格式化 | 单元测试 | E2E |
| 纯样式、文案、颜色令牌、文档 | 不新增自动化测试；由 DESIGN.md 与视觉验收覆盖 | 断言 CSS 类名、文案字符串或文档措辞 |
| 定时任务、重试、超时 | 单元测试覆盖计算逻辑，集成测试覆盖真实调度一次 | 依赖 sleep 等待真实时间流逝 |

强制规则：

- 行为变更先有失败测试；未观察到失败就写实现，视为未验证。写了实现才补测试，删除实现重写。
- 禁止用 sleep、固定等待或重试掩盖时序问题；用条件等待并设上限。
- 禁止删除、跳过或放宽失败测试来变绿。
- 禁止断言实现细节（内部调用次数、私有字段）代替断言可观察行为。
- 断言机器可消费的值（解析后的字段、稳定令牌、边界错误码），不断言面向人阅读的散文。
- 集成测试必须使用自有隔离资源并清理；不得连接或改写开发库。
- 外部依赖模式的全套集成和 E2E 入口要求三项测试连接齐全，缺项时在创建资源前失败。直接运行单个 Go 包时，以用例实际执行结果计算覆盖，跳过不算通过。
- 配置用例断言的是 YAML 默认值，`TestMain` 会清空 `SPX_*`：本地 source 过 `.env` 时不会再出现与环境相关的假失败。

## 原则

按可观察行为和最小必要边界选择测试层次，越高层越少、越聚焦，不规定机械比例。单元测试覆盖规则和边界；集成测试覆盖真实组件契约；E2E覆盖关键用户旅程。一个断言能在低层可靠验证，就不在每层重复穷举。

| 层次 | 覆盖内容 | 不应承担 |
|---|---|---|
| 单元/组件测试 | 纯规则、状态转换、输入边界、配置优先级、界面交互；外部I/O隔离 | 真实数据库约束或整个系统是否可用的证明 |
| 集成测试 | PG事务/FK/迁移、会话持久化、服务间认证及错误契约、真实Redis限流；含核心失败/并发不变量 | 每个分支、一次性排障步骤、工单复现记录、UI逐按钮验证 |
| E2E | 浏览器通过真实Web/API/数据库完成少量完整核心流程，验证最终用户结果与访问边界 | 重复覆盖所有字段校验、排列组合、模板演示或Mock登录 |

“核心流程”包含有价值的拒绝与恢复路径，不仅成功路径；例如越权访问必须拒绝属于长期安全契约。只有实际组件边界才能暴露的问题，不能用Mock替代后仍声称集成已验证。

## 缺陷修复验证

- 临时排障脚本、浏览器操作记录、某次工单复现不直接加入长期集成/E2E套件。
- 回归优先放能稳定定位原因的最低层，命名描述长期行为，不以bug编号、修复日期或实现细节归类测试。
- 如果缺陷暴露了核心组件契约或用户旅程的缺口，补充/更新该契约或现有流程测试；不要为同一问题在多个层次各复制一套复现步骤。
- 一次验证通过不代表需要永久保存脚本；长期保留的用例必须说明其保护的核心行为，范围以需求验收为依据。

## 结构与工具

- Go单元测试随被测包放置，使用标准testing、清楚的子测试名和有价值的表驱动；集成测试采用`*_integration_test.go`和`integration`构建标签，显式选跑。
- 项目前端单元测试放`src/apps/web/tests/unit/`，使用Vitest验证导航、身份边界和国际化消息/组件；与生产页面分开维护。
- 平台浏览器E2E统一放`src/apps/web/tests/e2e/`，采用Playwright；账号、角色和会话按测试隔离。套件连接 IAM、Console、Ingest 和数据库，不Mock认证。
- 工具选型和测试数据都属于测试，不在生产逻辑增加绕过认证、强制管理员或跳过迁移的开关。

## 可执行入口

本地全栈验收优先使用已配置的测试服务。根公开模板的 Tests 分组列出测试专用设置。需要复用本地测试服务时，在私有 `.env` 或进程环境中显式配置 `SPX_TEST_POSTGRESQL_URL`、`SPX_TEST_REDIS_URL` 和 `SPX_TEST_KAFKA_BROKERS` 后运行以下命令。进程环境优先。缺少任一项时入口会提前报错。Kafka 账号需要创建和删除测试主题、使用和删除测试消费组的权限。套件按本次命名的确切资源回收，包括用例失败后的正常收尾。

```sh
make test
make catalogs
make typecheck
make build
make integration ARGS="--race"
make install-browsers
make test-e2e
```

以上入口在macOS、Linux、PowerShell与`cmd.exe`中统一通过GNU Make执行；Makefile配方不依赖POSIX shell，平台差异由Node脚本承担。`make test`先由[scripts/test-scripts.mjs](../../scripts/test-scripts.mjs)枚举脚本测试，再运行 Go 与 Web 单测，不依赖shell通配符展开。

CI 的 `Integration (ubuntu-24.04)` 任务使用 `make integration ARGS="--docker --clickhouse"`。该任务启动临时 PostgreSQL、Redis、Kafka 和 ClickHouse，结束后只清理本次资源。宿主机使用与 PostgreSQL 服务端主版本相同的 `pg_dump`。ClickHouse 必须执行空库迁移、重复执行、历史事件回读和备份恢复。本地使用独占的外部 ClickHouse 时，设置 `SPX_TEST_CLICKHOUSE_URL`（账号密码使用 URI 编码），授予测试账号创建及删除临时库、测试用户和授权的权限，再传入 `--clickhouse`；配置了文件备份目标时可显式设置 `SPX_TEST_CLICKHOUSE_BACKUPS=1` 复验恢复。只有显式传入 `--clickhouse` 才运行事件存储测试。
外部 Redis 优先使用专用测试库。测试仅清理随机测试账号/会话拥有的精确键，共享来源桶保留并按原 TTL 到期，禁止 FLUSH 或前缀清理。PG测试连接需要创建独立测试库的权限；测试只删除自己创建的`spx_test_<UUID>`数据库。
备份恢复用例使用与服务端兼容的 pg_dump/pg_restore；外部PG无需构建应用容器，测试仍创建独立随机数据库。

CI 和需要独立依赖版本的本地复现可显式传入 `--docker`。此选项每次创建 PostgreSQL、Redis、Kafka 三个容器并使用随机端口。普通浏览器走查直接使用已启动的 Web 服务。同时运行开发栈和全栈 E2E 时使用独立的项目目录，分别保存进程登记和 Next.js 构建输出。
浏览器套件启动 Web、Ingest 及 IAM、Console 的独立测试副本。CI 的 `E2E (ubuntu-24.04)` job 用 `make test-e2e ARGS="--docker"` 跑同一套用例，并用 `TZ=Asia/Shanghai` 让浏览器不在 UTC，从而覆盖展示时区偏好。
浏览器环境先本地构建 Next.js，再通过 preview 入口启动并等待页面与 API 就绪；不连接正常开发库、不部署服务。它验证默认管理员初始化登录、新用户直接登录、主动改密、管理中心角色编辑、权限委派、跨标签退出、越权访问拒绝，以及解析规则创建、设备推送和只读访问。
不读取或改写开发数据库，也不使用开发登录凭据。

Playwright使用单worker、有界条件等待和零重试。禁用trace与视频，避免收集密码、Cookie；
必要截图写入被忽略的`test-results/`，不进入仓库。

依赖漏洞检查：

```sh
GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./src/...
```

PostgreSQL 在隔离数据库应用 goose 迁移并执行 sqlc 查询。目录检查核对 Redis 键、结果码、权限与接入协议。Ingest 的接入、审计、归档和回查需要真实 PostgreSQL、Redis、Kafka 与 ClickHouse。见 [Ingest 验证入口](../../src/apps/ingest/README.md) 与[共享契约](../../src/packages/README.md#跨语言契约)。

内置规则随 [Ingest 目录](../../src/apps/ingest/schema) 发布。验证时用真实 ingest-vrl 编译脚本、执行样例并核对事件类与 OCSF 字段。单独运行 Go 单元测试不能替代这项验证。真实 PostgreSQL 用例另行验证安装、重复迁移和管理事务。性能验收应注明数据集、并发、CPU、内存和依赖延迟。

自动化检查及其触发条件见 [CI 工作流](../../.github/workflows/ci.yml)。

## 安全与供应链检查

前三道闸门以退出码阻断且不依赖 GitHub Advanced Security；CodeQL 用 advanced setup 工作流实现，公开仓库免费，私有化后需要 GitHub Code Security。CI 的 `security` job 与
`test`/`quality` 并行，不在关键路径上。

| 闸门 | 工具与版本 | 覆盖 | 本地入口 |
| --- | --- | --- | --- |
| 工作流与 action 用法 | zizmor（官方 action，仅高危+高置信阻断） | 未固定 action、脚本注入、权限过宽、缓存投毒 | `uvx zizmor .`（需 uv） |
| 提交内容中的密钥 | gitleaks v8.28.0 | 工作树全量扫描（`.env.example` 等模板也在扫描范围） | `make security` |
| 依赖已知漏洞 | osv-scanner v2.7.1 | `go.mod` 与 `pnpm-lock.yaml` | `make security` |
| 源码语义分析（SAST） | CodeQL（`codeql.yml`，Go + TypeScript） | 注入、路径穿越、SSRF、硬编码凭据等可数据流追踪的缺陷 | 无法本地运行，仅在 CI |

**action 固定到 commit SHA。** 依据 [GitHub 安全加固指引](https://docs.github.com/en/actions/security-for-github-actions/security-guides/security-hardening-for-github-actions)
与 OpenSSF Scorecard 的 Pinned-Dependencies 检查：浮动标签（`@v4`）可被上游改写，SHA 不能。
升级由 Dependabot 的 `github-actions` 生态跟进，它会同时更新 SHA 与行尾的 `# vX.Y.Z` 注释。

**忽略与白名单的规则**（两个配置文件都在仓库根目录；被 dismiss 的告警登记在
[安全例外登记](security-exceptions.md)，无登记视为未处理）：

- `.gitleaks.toml` 只允许排除本地/构建产物（`node_modules`、`.next`、`logs`、`.spx`、`.env`）。
  禁止在 `allowlist.paths` 里加业务代码路径；误报用 `[[rules.allowlists]]` 精确到规则与正则。
- `osv-scanner.toml` 的每条 `[[IgnoredVulns]]` 必须写明 `reason` 与 `effectiveUntil`（不超过 6 个月），
  到期后 osv-scanner 会重新报出，强制复审。运行期漏洞必须修复或升级。VRL 首次合入的三条停止维护通告是按编号登记的限时例外，见[安全例外登记](security-exceptions.md#vrl-停止维护通告限时例外)。

## 环境和稳定性

真实集成与E2E使用显式测试连接、独立数据库/schema、账号、实例命名空间与端口；不能默认读开发/生产DSN后执行清理。测试启动可显式创建隔离容器，也可使用已提供测试环境，不要求所有开发者安装Docker。缺少集成依赖应明确失败或被明确标记为未执行，CI验收任务不能静默skip后变绿。

每个用例可独立运行、可重复，准备和回收只作用于本次拥有的数据。失败也执行受控清理，避免依赖顺序、固定账号或共享Cookie。依赖就绪和业务完成使用健康检查、条件断言与有界等待，不使用固定sleep或提高重试次数掩盖不稳定。

E2E优先语义定位（role/label等）和用户可见结果，避免内部CSS、DOM结构和截图尺寸耦合；业务旅程不Mock自己负责的认证或授权。外部第三方可在明确边界使用受控替身，报告说明真实验证到哪里。

失败保留必要诊断，密码/Cookie/API Key与个人数据脱敏；截图、trace和测试产物放gitignored目录。覆盖率是发现缺口的辅助指标，不通过镜像实现、只断言调用次数或重复测试抬高数字。

## 参考

[The Practical Test Pyramid](https://martinfowler.com/articles/practical-test-pyramid.html)讨论分层及组合；[微服务测试策略](https://martinfowler.com/articles/microservice-testing/)区分单元、组件边界与E2E；[Playwright最佳实践](https://playwright.dev/docs/best-practices)强调用户行为、隔离及稳定定位；[Go测试文档](https://go.dev/doc/tutorial/add-a-test)给出标准testing入口。本项目不机械套用某种比例或把所有回归归为E2E。

## Web 模块测试

前端测试和工具配置由 `src/apps/web/` 维护：`vitest.config.mts`、`playwright.config.ts`、`src/apps/web/tests/unit/`、`src/apps/web/tests/e2e/`。根命令只编排 Go/脚本检查并转发 Web 命令，不持有前端测试依赖。

构建与类型检查覆盖全部 Next.js 路由。E2E 使用真实 Cookie、CSRF、主动改密、角色权限和越权拒绝。通过 `make test-e2e ARGS="--grep <名称>"` 可定向运行。安装浏览器使用 `make install-browsers`。原作者站点统计、仓库星数和托管配置已移除；测试不依赖这些外部服务。

国际化回归还覆盖中英文词典键、ICU变量和复数、Dashboard真实组件的双语渲染。既有IAM浏览器用例在登录前显式选择中文，独立于默认语言；语言切换浏览器检查覆盖 Cookie 持久化、html lang、元信息和桌面菜单不换行。

## 本地框架检查与人工浏览器验收

```sh
make catalogs-generate
make catalogs
make test
make typecheck
make lint
make vet
make lint-go
make vuln-go
make build
make integration ARGS="--race"
make test-e2e
make test-e2e ARGS="--manual"
```

`make sqlc-vet` 从进程环境或根 `.env` 读取 `SPX_TEST_POSTGRESQL_URL`，该连接须允许建库。它建一个独立临时库、应用迁移、把每条生成查询 PREPARE 一次后删除该库和本次的临时配置。CI 的 `Static checks` 任务用隔离的 PostgreSQL 运行同一步。

`catalogs:check` 同时执行迁移边界检查（`scripts/migrations-check.mjs`）：每个模块的迁移只能引用自己 schema 内的对象，跨 schema `REFERENCES` 直接失败；其表驱动测试随 `make test`（`scripts/test-scripts.mjs`） 运行。

`lint-go`固定golangci-lint v2.15.0，`vuln-go`固定govulncheck v1.9.0，均使用项目Go 1.27.5工具链；纯本地命令，不触发部署或远程CI。漏洞扫描的“已调用符号”与仅模块/包引用的结果分别报告，不把工具运行失败当作零漏洞。

manual模式创建相同的独立双副本栈，在权限0600的临时文件中提供仅本次测试的URL/账号，保持运行等待标准输入结束，再精确清理本次资源。不要把此文件、凭据、截图或trace提交到仓库。浏览器操作按AGENTS.md委派到专用代理；桌面/窄屏、双语切换及刷新、主题各选项和CRM V1基准、核心管理流程及console/network都需实际检查，不能以自动化成功代替视觉验收。


## 可信入口与生命周期回归

全栈 E2E 启动 Web、IAM、Console 和 Ingest。可以提供上面的三项测试连接，或显式 `--docker` 创建测试组件。远程 PG 只创建/删除本次随机临时库；Redis 只删除该库唯一账号/会话的精确键，不执行 FLUSH 或全平台前缀清理，也不删除共享来源桶。共用 DB 时来源桶仍共享计数并按原 TTL 到期，测试账号必须唯一。使用共享组件前需明确确认环境。备份恢复集成另需兼容版本的 pg_dump/pg_restore。
接入限流与统计测试使用 `SPX_TEST_REDIS_URL`。测试接入使用独立 UUID，按实际创建的键回收。

Ingest 服务使用 `go test ./src/apps/ingest/...` 运行 Go 单元测试。CI 在 `src/packages/rust` 中运行 `cargo test --workspace --locked`。集成测试和浏览器测试使用安装在 PATH 上的执行器，见 [Ingest 安装说明](../../src/apps/ingest/README.md#本地-vrl-执行器)。用 `make integration ARGS="--clickhouse"` 运行显式隔离的 PostgreSQL、Redis、Kafka 和 ClickHouse 测试。

共享 HTTP 生命周期的真实监听测试覆盖后一个绑定失败释放前者、多个监听并行停止接收、默认及自定义 BaseContext 的活跃事件流观察退出取消，并保留自定义上下文值及无强杀退出；执行 `go test -race ./src/packages/go/httpx`。服务自身的资源仍由各 bootstrap 拥有，测试不停止已有进程。定向 Axios 边界测试使用真实本机 HTTP 响应覆盖迟到 401、错误密码及无效写入确认，不以手写 mock 实现代替网络/Axios 行为。


## 配置托管超级管理员

管理员测试账号由隔离环境首次初始化。覆盖本人修改密码、旧会话撤销、重新初始化保留凭据，以及管理接口拒绝停用、删除或重置初始管理员密码。数据库集成覆盖同名普通账号冲突、并发首次创建和内置身份唯一约束。

[身份 E2E](../../src/apps/web/tests/e2e/auth.spec.ts) 覆盖个人资料、用户、角色和审计页面，验证明暗主题、窄屏操作入口、托管账号保护、分页和筛选。

用户与角色流程回归覆盖真实服务端搜索、10 条候选及滚动续页、禁用候选、Unicode 名称约束，以及二次认证出错、取消和成功后的表单行为。测试辅助命令仅允许对 `spx_e2e_<随机值>` 所有者库中的指定测试账号缩短认证时间，不在生产加入过期开关，也不等待真实 30 分钟。通用表单在确认成功后重试原提交一次；取消确认须保留草稿。验证以业务写入结果为准。


## IAM 统一入口

IAM 真实 HTTP 用例在同一监听验证用户路由和 `POST /api/v1/iam/authorize`：仅用户 Cookie、错误服务凭证、超出白名单的 action 均不能获得服务授权；仅服务凭证不能访问用户身份接口。授权响应不能设置浏览器 Cookie，原用户的写请求仍校验 Origin/CSRF；旧 `/internal` 路由返回 404。

`internal/bootstrap/serve_integration_test.go` 使用远程组件的自有临时库验证HTTP 的真实启动/就绪/退出；HTTP 后端与 HTTPS 浏览器公开地址独立。标准客户端测试保留不可信证书拒绝，不增加应用 CA 配置。完整浏览器双副本栈默认 HTTP，不生成证书、不申请额外内部端口。


统一配置回归覆盖：同一根 IAM HOST/PORT 到达 Web 和 Console；连接位置不影响 BIND_HOST；公开 HTTPS 不改变 Web 本地监听端口；Web 缺少连接配置明确失败，不回退硬编码地址。根脚本测试验证环境隔离、示例后备构建且不创建私有文件；真实 Preview 使用官方 @next/env 和原生 CLI 启动 Web。

## 启动预检回归

`node --test scripts/preflight.test.mjs` 在临时工作副本运行真实 Go CLI：后续模块配置无效时，断言迁移尚未执行且没有业务日志。原生命令测试把依赖指向不可达本机端口，验证 `check-config` 不发起运行连接；字段诊断断言不包含输入秘密。`make config [MODULES="模块"]` 本身是离线校验，不等同于集成测试或网络就绪验收。

涉及服务动作或审计目标的改动，使用受限服务凭据验证权限预检，并从真实资源路由检查 IAM 审计查询结果。审计表约束与去重使用隔离 PostgreSQL 验证。
