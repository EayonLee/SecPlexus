# Go 模块目录与业务资源归属

Ingest 的后续目录调整见[内部目录分层](../ingest-internal-layout/spec.md)。下文保留当时的迁移范围。

**状态**　目录与命名约定已实施。本文记录存量代码改造范围，实施顺序及验收见[计划](plan.md)。后续新增代码遵循[后端工程结构与命名规范](../../development/backend-structure.md)，长期规则由该指南和根 [AGENTS.md](../../../AGENTS.md) 维护。

## 维护者的目标

- 找数据接入的 PATCH 接口，从资源路由找到请求模型、处理器、绑定规则的用例、带版本检查的写入、对应 SQL 和测试。
- 修改解析规则的样本约束，能找到定义的唯一拥有者，并确认表单请求、试算和保存使用同一语义。
- 排查已收到日志却查不到事件，能分别找到设备协议入口、标准事件发布、Kafka 位移提交和 ClickHouse 写入。
- 新建模块时可以直接判断哪些目录要建。Console 这样的服务可以只实现路由和响应，不用生成一套空的存储目录。

## 上游依据与采用范围

| 一手来源 | 可验证的实践 | 在本项目的决定 |
|---|---|---|
| [Go 模块组织](https://go.dev/doc/modules/layout)和[包命名](https://go.dev/blog/package-names) | Go 支持在同包内按文件组织职责，`internal` 限制外部导入；包名和导出名一起构成调用语义。 | 私有实现进 internal。先按业务分文件，有实际调用边界时再拆包。十个基础目录名属于本项目约定。 |
| Mattermost 同一版本的[频道 API](https://github.com/mattermost/mattermost/blob/bb899772282ba447d6c96b6c49045ca0f7ffba21/server/channels/api4/channel.go)、[频道用例](https://github.com/mattermost/mattermost/blob/bb899772282ba447d6c96b6c49045ca0f7ffba21/server/channels/app/channel.go)和[存储](https://github.com/mattermost/mattermost/blob/bb899772282ba447d6c96b6c49045ca0f7ffba21/server/channels/store/sqlstore/channel_store.go) | 从不同层的文件名均能识别 channel。 | 固定各层入口，同一资源的中英文术语和代码词根跨层对齐。 |
| Harbor 同一版本的[项目 HTTP 处理器](https://github.com/goharbor/harbor/blob/3cc8b5c161d34de16b27c17d1b2fc4bc5a7a046f/src/server/v2.0/handler/project.go)、[项目控制器](https://github.com/goharbor/harbor/blob/3cc8b5c161d34de16b27c17d1b2fc4bc5a7a046f/src/controller/project/controller.go)和[项目 DAO](https://github.com/goharbor/harbor/blob/3cc8b5c161d34de16b27c17d1b2fc4bc5a7a046f/src/pkg/project/dao/dao.go) | 同一资源的 HTTP 文件、业务子包和存储子包深度各异。 | handler、model、service、repository 分别决定何时按资源设子包；保留已有 Go、Gin、sqlc 技术栈和项目词汇。 |

## 目标边界

模块根按需启用 `cmd/`、`internal/`、`schema/`、`migrations/`，并保留根文件 `README.md`、`config.yaml`。内部基础位置为 bootstrap、config、router、handler、model、service、connection、enum、repository、testutil。服务自有 HTTP 中间件放 router/middleware，平台通用中间件由 httpx/middleware 维护。schema 存版本化业务契约，migrations 存版本化 DDL，HTTP model 和数据库生成行各归自己的边界。

| 模块 | 基础目录的实际使用 | 独立业务边界与理由 |
|---|---|---|
| IAM | 使用 bootstrap、config、router（含 middleware）、handler、model、service、enum、repository、testutil 和根 migrations。连接使用现有平台组件。 | account 的值规则和 authorization 的策略被业务之外的配置或仓储复用，两者可保留一级叶子包。登录、重新认证和会话作为 service/authentication 子包。 |
| Ingest | 十个基础位置均有实际职责。schema/events 维护事件契约，migrations 按 PostgreSQL、ClickHouse 分目录。 | input 拥有运行接入视图，parsingrule 拥有试算与实际执行共用的规则，pipeline 协调收取后的处理和发布，eventwriter 拥有独立消费生命周期。服务层管理规则和接入配置，仓储负责事实持久化。 |
| Console | 保留 cmd、internal 下 bootstrap、config、router、handler、model；模块根保留配置和说明。 | 已授权的访问上下文与就绪探测是现有入口。复用 IAM 客户端及平台中间件。上线自有持久化业务时再扩展。 |
| 共享包与工具 | src/packages/go 拥有已跨模块使用的库。工具跟随使用范围进入所属包、schema 或根 scripts。 | 模块拥有的权限、Redis 键、事件表和投递确认不因底层驱动相同而迁入共享包。 |

## 问题状态与交付界限

基于合并提交 `837fefd` 核对代码。[资源归属计划](../backend-resource-ownership/plan.md)已拆开混杂多类资源的 management_lists，统一 Parsing Rule、接入快照及修订写入术语，整理了事件字段目录路由、Console 上下文处理器和事件写入器。这些是新结构的起点。其事件拒绝审计、非法标识、接入更新、令牌轮换、服务权限预检、审计投递日志六类修复列入回归。

本次基线中的工程问题包括：IAM 中间件层级和管理处理器归属，Ingest 泛化的校验与运行统计包、装配目录内的运行任务、协议与解析包平铺，Console 文件词根不统一，CI 和维护说明引用具体路径。逐项证据及处置在[实施清单](plan.md)。代码迁移与验证进度由实施计划记录。业务 API、鉴权策略、持久化字段、配置键或部署拓扑若确需变动，单独提出契约变更。内部包迁移直接更新所有调用方。
