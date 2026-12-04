# SecPlexus IAM

IAM 管理账号、角色、权限、登录会话和操作审计。业务模块通过服务接口校验原用户权限，资源状态和可见性由资源所属模块管理。

[本地启动与验证](#本地启动与验证) · [工作流程](#工作流程) · [接口与契约](#接口与契约) · [数据与存储](#数据与存储) · [开发与运维](#开发与运维)

## 本地启动与验证

从仓库根目录，用统一入口

```sh
make config MODULES="iam"
# 填写根 .env 中的 IAM 凭据、PostgreSQL 和 Redis 连接
make compose-up SERVICES="postgresql redis"   # 已有实例可跳过
make dev MODULES="iam"
```

上述命令先执行 IAM 迁移与管理员初始化，再启动 IAM。

## 工作流程

```mermaid
flowchart LR
    B["Web 登录"] --> I["IAM 认证与会话"]
    I --> P["PostgreSQL 用户和会话"]
    I --> R["Redis 登录限流"]
    W["Console / Ingest 管理请求"] --> A["IAM 授权判定"]
    A -->|"会话、角色和权限"| P
    W -->|"审计投递"| D["IAM 审计"]
    D --> P
```

### 三个概念

**用户**是平台登录账号，用户名按小写形式唯一。**角色**将一组权限授予用户。**权限**由[权限目录](internal/authorization/permissions.json)中的稳定键标识，适用于单团队部署。

### 多角色，权限取并集

用户可以持有多个角色，显式授权经 `user_roles` 和 `role_permissions` 取得。IAM 还会合并所有已登录用户共享的 `authenticated` 角色权限。默认基线允许读取 Console 上下文、数据接入和解析规则。移除个人角色后，基线赋予的访问能力仍有效。委派权限另按操作者可授予的权限检查。[基线定义](internal/repository/baseline_roles.go) · [会话权限与委派](internal/service/service.go)

### 权限目录在代码里

IAM 自身管理操作使用的权限键示例：

```
iam.users.read       查看用户与角色归属        normal   无需近期认证
iam.users.manage     创建、修改、删除用户      high     需近期认证
iam.users.roles      分配用户角色              high     需近期认证
iam.users.reset      重置用户密码              high     需近期认证
iam.roles.read       查看角色与权限目录        normal   无需近期认证
iam.roles.manage     创建、修改、删除角色      high     需近期认证
iam.audit.read       查看审计事件              normal   无需近期认证
```

标记 `requires_recent_auth` 的权限要求操作者在近期认证窗口（默认 30 分钟）内确认过密码，
否则返回 `iam.recent_auth_required`。通用管理表单保留草稿。操作者在确认框完成二次认证后，表单用原值再提交一次；取消认证则停止提交。

清单在 `internal/authorization/permissions.json`，版本化管理。数据库持有运行时投影，由 `iam migrate` 同步。常驻服务只读核对迁移版本和目录条目。

权限键固定为 `module.resource.action`，这三段不单独存列而是由键解析得到：少一份可以漂移的副本。
目录里删掉的键不会消失，而是在下次迁移时标记为 `retired`——历史授权保留，但立即不再生效，
因此「删权限」不会留下一个仍然可用的幽灵键。

同步只按 `permission_key` upsert 元数据；键本身是唯一稳定标识，键变化等同新增权限，旧键在下次迁移时标记为 `retired`。已执行的 SQL 迁移不得修改；表结构变化必须新增前向迁移，不能要求部署侧删除 schema 或 Goose 版本表。

模块开发者定义「能做什么」，应用使用者决定「谁能做」。使用者没法凭空造出一个后端不存在的权限。

委派有上限。操作者只能把「自己当前持有 且 目录标记 delegable」的权限授予别人。持有 `iam.roles.manage` 不等于拥有全部业务权限。

### 一次授权判定怎么走的

接收 `POST /authorize` 时，HTTP 处理器先核对服务凭证与权限白名单，再检查转发的原请求和 CSRF、加载会话。随后在数据库事务中复核逻辑会话、读取角色与基线权限，并按目标权限检查近期认证窗口。

允许时返回 `allowed`、`decision_id` 和 `principal`。拒绝按错误协议返回。授权判定产生运行日志；IAM 管理写入另在业务事务中追加审计事实。[服务授权处理器](internal/handler/service_authorization.go) · [授权与管理事务](internal/service/service.go)

`GET /api/v1/iam/permission-catalog` 返回当前服务凭据获准执行的已登记动作，供 Console 和 Ingest 核对各自所需的权限。其管理 API 仍须携带原用户会话，由 IAM 进行权限判定。

### 内置数据来自数据库

迁移同步权限目录、内置超级管理员角色及登录基线角色。托管管理员在首次初始化时创建。

1. **权限目录**：以代码中的 `permissions.json` 为准，补充缺失键，更新描述、风险级别与可委派等元数据。
2. **超级管理员角色**：`name='超级管理员'`、`builtin=true`，权限是权限目录全部有效键；只补不删。该角色不可改名称、不可改说明、不可改权限、不可删除。
3. **登录基线角色**：迁移为 `authenticated` 补齐上文的三项读取权限。该角色的 `builtin` 标记为 false。其权限会并入每个登录用户的有效权限，调整前应按全体用户的影响范围评估。
4. **配置管理员**：`bootstrap.username/password` 写入 `users.configured=true`，并授予超级管理员角色；首次用 `initialize-administrator` 创建。默认登录名为 `admin`。部署方在首次初始化前设置独立密码。本人可在个人资料中修改密码，旧会话随即失效。

标记写在数据里：`roles.builtin` 标记内置角色，`users.configured` 标记配置托管账号。数据库对两列各有一个部分唯一索引（`roles_single_builtin`、`users_single_configured`），分别限制为至多一行；服务层据标记拒绝改名、改权限、删除、停用与他人重置密码。

超级管理员就是「持有内置超级管理员角色」这一条数据，不再有 `users.is_super_admin`。

配置管理员保留运维恢复入口。管理页面禁止删除、停用该账号或重置其密码。

明文不进响应和日志。

### 认证与会话

#### 覆盖范围

| 能力 | 状态 |
|---|---|
| 用户名密码登录 | ✅ |
| 登出 | ✅ |
| 二次认证（高风险操作前重新输密码） | ✅ |
| 本人改密 | ✅ |
| 会话校验（每个请求） | ✅ |
| 滚动续期 | ✅ |
| 令牌轮换 | ✅ |
| 即时撤销（改密/停用/恢复后） | ✅ |
| 并发登录限流 | ✅ |
| 账号锁定 | ✅ |
| 公开注册 | ❌ 不做 |
| SSO（OIDC/SAML） | ❌ 未实现 |
| MFA | ❌ 未实现 |
| API Token / SCIM | ❌ 未实现 |

**没有公开注册是刻意的。** 账号由持有 `iam.users.manage` 的管理员创建，超级管理员来自启动配置。谁能进系统必须有人负责。如果开放注册，任何知道域名的人都能建账号。

#### 会话机制

不用 JWT，用服务端会话 + Cookie。

```
登录
  → 校验密码（Argon2id）
  → 建逻辑会话（user_sessions）
  → SCS 在服务端保存逻辑会话 ID，向浏览器签发会话令牌
  → 返回 HttpOnly Cookie

后续需要用户身份的请求
  → 加载 Cookie
  → 查逻辑会话：状态 / token 摘要 / 账号版本 / 双超时
  → 续期 idle_expires_at（不超过 absolute）
```

三个机制配合

| 机制 | 作用 |
|---|---|
| **滚动续期** | 每次请求把空闲超时往后推，默认 30 分钟 |
| **令牌轮换** | 登录和二次认证时换新 token，旧逻辑会话标记撤销 |
| **账号版本** | 改密、停用、改配置时递增 `auth_epoch`，所有旧会话立即失效 |

`absolute_expires_at` 是硬上限，默认 8 小时，滚动续期不能突破它。

Cookie 特性

```
HTTP 环境   spx_session          HttpOnly, SameSite=Lax, Path=/
HTTPS 环境  __Host-spx_session   HttpOnly, SameSite=Lax, Path=/, Secure
```

浏览器先请求 `GET /api/v1/iam/auth/context`，取得响应中的 `data.csrf_token`。用户写请求用 `X-CSRF-Token` 发送这个值，并由浏览器携带 HttpOnly 的 `spx_csrf` Cookie。

#### 登录防爆破

三层防护

| 层 | 限制 |
|---|---|
| 按来源 IP | 每分钟 60 次 |
| 按账号 | 每 15 分钟 20 次 |
| 连续失败锁定 | 默认 5 次失败锁 15 分钟 |

限流计数在 Redis，Redis 故障时登录写操作返回 503，不放行。

密码计算有并发上限，同时最多 4 个 Argon2id 运算。这是防 CPU 打满，不是限用户。

失败登录也写审计（`outcome=denied`，`reason=invalid_credentials`），但只在有明确用户时递增失败计数。用户名不存在时也执行一次哈希比较，并返回相同的凭据错误。

登录限流的键格式、摘要编码和窗口秒数统一来自 IAM 定义，Go 使用由目录生成的键和常量，测试用同一构造入口清理精确键。[IAM Redis 键定义](schema/redis-keys.json)

#### 账号规则

**用户名** 3–39 位，字母开头、字母或数字结尾，中间允许 `.` `_` `-`。拒绝连续分隔符（`a--b`、`a..b`）。

保留名单阻止新账号占用系统概念标识，`root`、`system`、`master`、`support`、`security`、`api`、`null`、`undefined`。保留检查只在创建时做，不进入登录路径，否则已存在的账号会登不进去。

**密码** 12–128 个 Unicode 字符，不能含 NUL。用 Argon2id 哈希，存 PHC 格式（含参数）。

**邮箱** 可选，最长 254 字符，本地部分不超过 64。唯一性用小写归一后的生成列加部分唯一索引，空邮箱不参与唯一性。不剥离加号子地址（那是合法的），也不剥离点号（那只对 gmail 消费者账号成立）。

**显示名** 1–100 字符，不能含 NUL。

**时区** 可选，用户展示偏好。接受 `utc`、`browser` 语义值或合法 IANA 时区名。服务端始终以 UTC 存储和传输，这列只影响渲染。

## 接口与契约

### 别的服务怎么用

### 调用方接入

Console 在启动时使用配置中的 IAM 地址和服务凭证创建客户端，再由路由为 `/api/v1/console/context` 声明 `console.context.read`。共享中间件把原请求的会话、CSRF 和来源信息交给 IAM。授权结果包含 `allowed`、`decision_id` 和 `principal`。就绪检查用 `ValidateActions` 核对依赖的权限键；需要持久审计的服务通过 `RecordAudit` 提交事实。[Console 路由](../console/internal/router/routes.go) · [授权契约](../../packages/go/iamclient/types.go) · [审计与目录客户端](../../packages/go/iamclient/audit.go)

Rust 调用方使用 `spx-iam-client`。两种语言共用 IAM 所有的契约与固定样例，服务端授权和审计的实际行为以真实接口回归为准。[OpenAPI](schema/service/openapi.yaml) · [契约样例](schema/service/fixtures.json) · [Rust IAM 客户端](../../packages/rust/iam-client/src/lib.rs)

### 两条铁律

`POST /authorize` 同时校验调用服务、该服务允许查询的权限和原用户会话。`GET /permission-catalog` 与 `POST /audit-events` 校验服务凭证及相应权限，可在没有浏览器会话时调用。

配置长这样

```yaml
service_clients:
  console:
    token: "${SPX_CONSOLE_IAM_TOKEN-}"
    actions: [console.context.read, iam.permissions.read, iam.audit.write]
```

`actions` 是白名单，不在列表里的 action 一律拒绝。token 用 SHA-256 摘要比对，常数时间比较，防时序攻击。

### 当前接入情况

Console 与 Ingest 均作为独立服务客户端直连 IAM。Console 按用户会话请求 `console.context.read`，就绪探针读取权限目录。Ingest 按数据接入、事件读取和解析规则分别请求权限，并向 IAM 投递管理审计。IAM 的服务客户端白名单与用户有效权限共同约束授权结果。部署时分别配置每个客户端的凭证，并与调用方配置匹配。[服务客户端配置](config.yaml) · [权限权威清单](internal/authorization/permissions.json)

**维护权限时**，修改上述清单，从仓库根运行 `pnpm catalogs:generate` 和 `pnpm catalogs:check` 核对 Go、Rust 和 Web 派生物；再用真实授权请求验证允许、拒绝与退役键。迁移命令同步 PostgreSQL 中的权限元数据，用户和角色分配继续由 IAM 管理。遇到不一致，先比对运行版本的清单、派生常量、服务白名单和数据库权限状态，保留角色分配记录。恢复数据库后的会话处理见下文[运维命令](#运维命令)。

新增调用方时，在 IAM 的 `service_clients` 加入独立凭证和所需 action，在调用方启动时通过 `iamclient.New` 创建客户端并处理初始化错误。将客户端传给本模块路由，按声明的权限调用 `Authorize` 或共享鉴权中间件。重载配置按各自模块的启动方式重启 IAM 和调用方。[客户端实现](../../packages/go/iamclient/client.go) · [Console 路由示例](../console/internal/router/routes.go)

### 调用方必须做和不该做

必须做，需要哪个权限就在自己的路由声明里写死权限键，不从请求参数或浏览器提交的值取 action。IAM 只回答「这个已声明的动作允不允许」。

必须做，真实资源的归属自己查。IAM 说「这个用户有 `iam.users.read`」，不代表「这条业务记录他能看」。

不该做，读 IAM 的表。不该做，导入 IAM 的 `internal` 包。不该做，自己实现一套角色判断。

Console 在[路由注册](../console/internal/router/routes.go)中为上下文接口挂载共享鉴权中间件。

### API 一览

用户与服务接口均在 `/api/v1/iam` 下，由[路由注册](internal/router/routes.go)分别装配鉴权。另有 `/health/ready` 就绪检查。

**认证**

```
GET  /auth/context           CSRF 上下文
POST /auth/login             登录
POST /auth/logout            登出
POST /auth/reauthenticate    二次认证
```

**本人**

```
GET   /me                    账号、角色、有效权限与本人联系资料
PATCH /me                    更新时区偏好
POST  /me/password           本人改密
```

**用户**

```
GET    /users                      列表（含角色与创建时间，可按 role_id、status 筛选）
POST   /users                      创建
GET    /users/:id                  详情
PATCH  /users/:id                  修改
DELETE /users/:id                  删除
PUT    /users/:id/roles            设置角色 {role_ids}
POST   /users/:id/reset-password   重置密码
```

**角色**

```
GET    /roles                      列表（含更新时间、用户数，按 q 搜索名称、按 type 筛选）
POST   /roles                      创建
GET    /roles/:id                  详情（含权限键）
PATCH  /roles/:id                  修改名称与说明
DELETE /roles/:id                  删除（有用户持有或内置角色则拒绝）
PUT    /roles/:id/permissions      全量替换角色权限
```

角色详情已经返回权限键，所以没有单独的权限读取端点；持有某角色的用户由用户列表的 `roles` 字段表达，
所以没有 `/roles/:id/users`。授权影响预览（`/permission-preview`）没有前端调用方，已删除——
少一个端点就少一处需要鉴权与维护的契约。

**目录与审计**

```
GET  /permissions            权限目录（含 can_delegate）
GET  /audit-events           审计日志（单一列表，无范围裁剪）
```

**服务接口**

```
POST /authorize              服务凭证 + action 白名单 + 原用户上下文
POST /audit-events           服务凭证 + iam.audit.write，提交审计事实
GET  /permission-catalog     服务凭证 + iam.permissions.read，读取权限键目录
```

IAM 迁移 00003 将既有解析规则审计记录的目标类型更新为 `parsing_rule`，保留记录 ID。表锁持续到事务提交，记录较多时应在维护窗口执行，并在恢复接入写入前同步升级 Ingest。

服务审计的 `occurred_at` 可传 RFC 3339 发生时间。IAM 按 UTC 保存，省略时使用数据库时钟。同一个 `event_id` 重投只记录一次。

`/me` 返回 `principal`（含 `user_id`、`session_id`、`username`、`display_name`、`configured`、`auth_epoch`）、`roles`、`permissions` 与时区偏好，并带本人联系邮箱与账号创建时间。

统一响应 `{code, message, data, request_id}`。401 会话失效、403 授权拒绝、409 冲突、429 限流、503 依赖故障。

## 数据与存储

### 九张表

```
iam.users                 用户主表（含 timezone、configured、auth_epoch、email_normalized）
iam.password_credentials  密码哈希、失败计数、锁定
iam.roles                 角色（全局；内置标记 builtin）
iam.permissions           权限目录（运行时投影；键即标识）
iam.role_permissions      角色 ↔ 权限
iam.user_roles            用户 ↔ 角色
iam.user_sessions         逻辑会话（可枚举、可撤销）
iam.scs_sessions          SCS 服务端会话数据与过期时间
iam.audit_events          审计
```

三条值得知道的设计

**凭据与账号分表**：密码哈希、失败计数和锁定截止时间保存在 `password_credentials`。普通资料查询无需读取密码哈希。

**两张会话表**：`scs_sessions` 保存 SCS 编码的会话数据和过期时间；`user_sessions` 保存逻辑会话状态、令牌摘要、账号版本、空闲及绝对过期时间。撤销和身份校验依据逻辑会话。

**绑定直接指向全局对象**：`user_roles(user_id, role_id)` 的主键就是唯一绑定，`role_permissions(role_id, permission_key)` 指向角色与权限目录。没有作用域列，从存储层杜绝重复授予与悬空权限。

### 角色和用户的状态语义

角色没有 status（存在即可用，内置角色只读）。用户有 `active` / `disabled`。

这个简化是有意的。多一个状态就多一套状态机，每个查询都要带 `status='active'` 条件，而这些条件经常被忘记。删掉之后「存在即有效」是唯一需要记住的规则；用户状态只用于停用账号并撤销其会话。

### 审计

`iam.audit_events` 记录谁、什么时候、对什么、做了什么、结果如何。

```sql
actor_type      -- user / system / deployment_operator
actor_id        -- 操作者
actor_name      -- 快照，防止用户改名后追溯困难
action          -- 如 iam.roles.manage
target_type     -- user / role / session / platform / input / parsing_rule
target_id       -- 目标 ID
outcome         -- success / denied / failure
reason_code     -- 受控原因码
request_id      -- 跨服务关联
decision_id     -- 授权判定关联
metadata        -- 白名单字段，8KiB 以内
```

审计不带范围维度，也不按范围裁剪：单一列表按操作者名称（`actor`）、结果（`outcome`）和 UTC 时间范围（`from`、`to`）过滤。审计和业务变更在同一事务，要么都成要么都不成。审计写入失败会导致安全变更回滚。授权变更只记录差异（`permissions_added` / `permissions_removed`、`roles_added` / `roles_removed`），避免整份集合撑破 metadata 上限。

不记录密码、Cookie、原始请求体。

### 保留期

| 数据 | 默认 | 说明 |
|---|---|---|
| 审计记录 | 365 天 | 从 `occurred_at` 计算，配置为 `retention.audit_days` |
| 逻辑会话 | 30 天 | 从 `absolute_expires_at` 计算，配置为 `retention.session_days`。提前撤销不改变清理起点 |
| SCS 会话数据 | 按行的 `expiry` | 过期后可清理，无独立留存天数 |

部署侧调度 `iam maintain`。每次每表最多删除 1,000 行，有积压时需继续运行。[清理 SQL](internal/repository/queries/maintenance.sql)

## 开发与运维

### 技术架构

#### 模块间关系

Web 按模块前缀将请求转发给 IAM、Console 或 Ingest。Console 和 Ingest 的受保护接口各自调用 IAM 授权。设备推送使用数据接入令牌。IAM 用 PostgreSQL 保存账号、会话与审计，用 Redis 做登录限流。

#### IAM 的请求链路

```
浏览器
   HttpOnly Cookie（spx_session）+ CSRF token
      ↓
Web（Next.js）
   同源窄代理 /api/v1/iam/*
      ↓
IAM（Go + Gin，:8081）
   ├─▶ PostgreSQL（iam schema）
   └─▶ Redis（限流计数）
```

Web 只做转发，不解析账号，不合并权限。Cookie 原样传。

单端口，用户接口和服务接口共用 `/api/v1/iam` 前缀，并由同一个 Gin 引擎按各自中间件注册。账户、用户、角色的组内路由按职责维护。应用内明文 HTTP，HTTPS 由外层反向代理终止。[路由入口](internal/router/routes.go)

#### 技术选型

| 用途 | 选择 | 为什么 |
|---|---|---|
| HTTP | Gin | 原生路由、中间件和错误链 |
| 数据访问 | sqlc（生成类型化查询）+ pgx v5 | SQL 是唯一事实源，列名/类型/参数在编译期受检查；schema 取 goose 迁移，不维护第二份 DDL。见 [数据访问规范](../../../docs/development/data-access.md) |
| 驱动 | pgx v5 | 连接池只有一份：`database/sql` 适配、SCS 会话存储和迁移检查共用它 |
| 会话 | SCS | Cookie 编码、续期、store 接口现成 |
| 密码 | Argon2id | 内存硬，抗 GPU 爆破 |
| CSRF | gorilla/csrf | 标准实现 |
| 迁移 | Goose | 显式执行，版本记录在库，不做启动自动建表 |
| 命令 | Cobra | 启动、校验、迁移与账号维护 |
| 配置 | Viper + mapstructure | YAML 声明环境占位，严格类型解码 |

### 运维命令

```sh
go run ./src/apps/iam/cmd check-config         --config src/apps/iam/config.yaml
go run ./src/apps/iam/cmd serve                --config src/apps/iam/config.yaml
go run ./src/apps/iam/cmd migrate --config src/apps/iam/config.yaml
go run ./src/apps/iam/cmd initialize-administrator --config src/apps/iam/config.yaml
go run ./src/apps/iam/cmd status               --config src/apps/iam/config.yaml
go run ./src/apps/iam/cmd maintain             --config src/apps/iam/config.yaml
go run ./src/apps/iam/cmd revoke-after-restore --config src/apps/iam/config.yaml
go run ./src/apps/iam/cmd reset-password --user-id <uuid> --config src/apps/iam/config.yaml
```

`check-config` 离线校验，不连数据库不建日志。改完配置先跑这个。

PG 和 Redis 的分项连接配置由 IAM 迁移、初始化和常驻服务按需读取。端口、登录限流、锁定策略、会话与留存都在根 `.env.example`。整栈 Compose 使用 Docker 日志轮转，独立运行的文件日志选项在 IAM 分组中以注释展示。 [配置指南](../../../docs/development/configuration.md)


`status` 只读，不因状态查询隐式建表。

`maintain` 清理过期数据，每次每表最多 1000 条。用部署已有的调度器执行并记录退出状态。Compose 部署沿用同一项目名和环境，可用 `docker compose run --rm --no-deps iam maintain`，完整 Compose 参数见[部署架构](../../../docs/design/architecture/03-deployment-architecture.md#开发-compose)。

`revoke-after-restore` 必须在数据库恢复后、开放流量前跑。否则备份里的旧会话会复活。

`reset-password` 是运维兜底，交互式无回显输入，走和普通改密一样的用例，撤销会话、写审计，不会顺便提权。初始管理员可通过个人资料修改自己的密码。

### 首次启动做了什么

```
迁移建表
      ↓
同步权限目录 + 内置超级管理员角色（builtin=true）
      ↓
首次写入配置管理员（configured=true）并授予超级管理员角色
      ↓
校验 schema 版本和配置管理员状态
      ↓
serve 就绪
```

没有安装页面。管理员是配置给的，直接去登录页登。

迁移同步权限目录与内置角色。首次管理员初始化使用已有角色，由 `initialize-administrator` 完成，重复执行保留账号及凭据。命令拒绝接管已有普通账号。

### 配置

配置在 `src/apps/iam/config.yaml`，每项都有中文注释说明是什么、默认值为什么这么定、改了会怎样。

必填四项，由环境变量或私有 `.env` 提供

```
SPX_IAM_CSRF_KEY            32 字节，签名 CSRF token
SPX_IAM_BOOTSTRAP_PASSWORD  超管密码，12–128 字符
SPX_CONSOLE_IAM_TOKEN       Console 调 IAM 凭证，32–512 字节
SPX_INGEST_IAM_TOKEN        Ingest 调 IAM 凭证，32–512 字节，使用独立值
```

管理员密码没有默认值。IAM 用 `SPX_IAM_BIND_HOST` 监听；其他模块用 `SPX_IAM_HOST` 连接 IAM。

关键默认值

| 配置 | 默认 | 约束 |
|---|---|---|
| `session_idle_timeout` | 30m | > 0 |
| `session_absolute_timeout` | 8h | ≥ idle，≤ 168h |
| `reauth_window` | 30m | > 0 |
| `login_max_failures` | 5 | 1–100 |
| `login_lock_duration` | 15m | > 0 |
| `audit_days` | 365 | 1–36500 |
| `session_days` | 30 | 1–36500 |

改配置要重启，不热更新。

### 实现结构

```
src/apps/iam/
  cmd/main.go              命令解析、配置加载、选择启动或维护入口
  config.yaml              配置、环境占位、默认值
  migrations/              版本化 SQL，已执行的脚本不修改
  internal/
    bootstrap/             创建依赖、组装服务、失败清理
    config/                类型化加载和校验，不建连接
    router/                路由注册
    handler/               请求绑定、统一错误映射
                           用户、角色、权限及审计按业务资源分文件
    router/middleware/     Session 提交屏障、CSRF、服务凭证、登录 IP 限流
    service/               用例、最终授权、事务、审计顺序
    repository/            sqlc 查询、锁、初始化、维护
    service/authentication/ 凭证用例、SCS、可撤销逻辑会话、限流
    authorization/         权限求值和委派规则（不依赖 HTTP 和存储）
    account/               账号、密码、邮箱、显示名、时区规则
    enum/                  数据库中封闭取值的 Go 常量（status、state、actor_type…）
    model/                 HTTP DTO 和请求边界校验
    testutil/              集成测试的隔离数据库
```

配置和存储也使用 account 的账号值规则、authorization 的权限词汇与策略，两者作为模块私有业务包。登录与管理密码操作共享 bootstrap 装配的哈希并发预算。

分层原则，handler 只管 HTTP，service 管事务和业务不变量，repository 管 SQL，authorization 是纯函数不碰 IO。
目录、依赖方向与命名遵循[后端工程结构规范](../../../docs/development/backend-structure.md)。

表结构、封闭取值、注释与索引遵循[数据库设计规范](../../../docs/development/database-design.md)：
每个业务表与列都有注释（[IAM 建库迁移](migrations/00001_init.sql)），`status`/`state`/`risk_level`/`actor_type`/`outcome`
的取值在 `internal/enum` 定义一次，Go 代码比较常量而不是字符串字面量。

想换授权求值引擎（比如将来上 Casbin 或 OpenFGA），改 `authorization` 一个包就行。

### 会话提交屏障

IAM 独有的一处机制。

SCS 的 `LoadAndSave` 不能保证「会话写库失败时不发送成功响应」，所以 IAM 的非流式响应先写进缓冲区，确认 SCS 持久化成功后才发给浏览器。

失败时补偿撤销已创建的逻辑会话，然后返回 503。不会出现「浏览器拿到 Cookie 但服务端没这个会话」的哑状态。

该提交屏障仅用于由 IAM 管理浏览器会话的路由。

### 管理写操作用统一事务边界

所有管理写走同一个 `Manage` 方法

```
取 advisory 事务锁（串行化低频管理写）
  ↓
按 UUID 顺序锁涉及的用户
  ↓
重新验证操作者会话版本和当前权限
  ↓
校验目标（内置角色/配置管理员不可变）
  ↓
执行业务变更 + 写审计
  ↓
提交
```

串行化低频管理写，比在多个入口分别处理竞态简单。登录和普通业务读不持这把锁。

### 登录防护

两道独立的闸门，避免把「暴力破解」和「账号锁定」混成一个机制：

| 维度 | 机制 | 配置 |
| --- | --- | --- |
| 账号 | 连续失败 5 次锁定 15 分钟，到期自动解锁 | `login_max_failures`、`login_lock_duration` |
| 来源 | 每 IP 每分钟 60 次认证请求 | `login_ip_rate` |
| 账号 | 每 15 分钟 20 次认证请求 | `login_account_rate` |

**密码确认的失败不计数。** 操作者已经持有有效会话，把输错的 sudo 密码计入锁定，
等于让一次手滑把管理员锁在门外——这是可用性缺陷，不是安全收益。

### 会话只存认证状态

`user_sessions` 里没有 IP 和 User-Agent：没有设备管理界面时这两列没有消费者，留着只是"以后可能有用"的
猜测。登录来源写进登录审计的 `metadata.client_ip`，溯源时按 `request_id` 与接入层日志对齐——
审计是取证事实的归属地，会话表只回答"这个会话还有效吗"。

审计表另有追加写约束：触发器拒绝 `UPDATE`，`DELETE` 只在保留期清理的事务里通过
`iam.audit_purge` 变量放行。代码里没有任何路径能改写历史。

### 内置数据保护

平台始终保留内置超级管理员角色与至少一名持有它的 active 账号。会破坏这条的写操作返回 409，并发场景也覆盖：

| 不变量 | 结果码 |
| --- | --- |
| 内置角色不可改名、改说明、改权限、删除 | `iam.builtin_role_immutable` |
| 配置管理员不可删除、停用、改密、摘除内置角色 | `iam.configured_user_immutable` |
| 必须留下至少一名启用中的超级管理员 | `iam.last_super_admin` |
| 不能删除或停用当前登录账号 | `iam.self_target_forbidden` |
| 仍有用户持有的角色不可删除 | `iam.role_in_use` |
| 角色名全局唯一 | `iam.role_name_taken` |

配置管理员必须保留内置超级管理员角色。删除其他用户时，该用户自己的角色绑定、凭据和逻辑会话随之删除。该用户创建的其他角色或授权记录保留，创建人外键置空。审计保留原操作者快照。[外键与审计表定义](migrations/00001_init.sql)

## 几个容易被误解的点

**它不是 OAuth 服务器。** 没有 client credentials、没有 scope、没有 refresh token 这套 OAuth 词汇。有登录、有会话、有滚动续期和令牌轮换，但不是 OAuth 协议。

**它也做用户登录。** `POST /auth/login` 是真账号密码登录，返回 HttpOnly Cookie。不只是服务间认证。

**它不缓存授权结果。** 每次判定都读数据库。

**Console 不是必经中转。** 其他模块要验权限直接调 IAM，不用经过 Console。

**角色是全局的。** 没有作用域列，也没有「同一角色在不同范围表现不同」的语义；一个角色被哪些用户持有由 `user_roles` 决定。

**用户的角色与用户的停用语义不同。** 角色没有 status（存在即可用，内置角色只读）；用户有 active/disabled，停用即撤销其全部会话，而改显示名称或邮箱不撤销会话。

## 相关文档

- [技术架构](../../../docs/design/architecture/02-technical-architecture.md) 全景服务划分和数据流
- [配置指南](../../../docs/development/configuration.md) 字段、优先级、重启要求
- [测试指南](../../../docs/development/testing.md) 怎么跑单元、集成、E2E
- [角色管理开发示例](../../../docs/development/role-management.md) 从协议到前端的一条完整链路
- 管理操作失败时，用响应的请求号关联 `http.completed`、`iam.management.completed` 和 `postgresql.failed`。例如 `phase=append_audit` 意味着审计写入阶段失败；提交未获确认时用审计事实核实结果。
- 登录或二次认证失败先看 HTTP 状态。429 表示真正超过限额，503 可能来自 Redis；用相同请求号的失败原因和依赖就绪状态区分。
- [日志与错误定位](../../../docs/development/observability.md) 用 request_id 串起跨服务排障

服务审计写入校验目标类型与非空 UUID；标准事件使用 `event`，合法 ID 可关联到事件回查的审计事实。
