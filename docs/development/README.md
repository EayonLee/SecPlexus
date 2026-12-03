# 开发指南

先从所属应用的 README 了解运行流程、接口和数据，再按改动类型使用对应规范。

| 工作 | 规范 | 模块示例 |
| --- | --- | --- |
| 找到代码、划分职责或命名 | [后端结构与术语](backend-structure.md) | [Ingest 的 Rust 模块](../../src/apps/ingest/README.md#代码目录与平台契约) · [IAM 的 Go 模块](../../src/apps/iam/README.md#实现结构) |
| 增加字段、约束和索引 | [数据库设计](database-design.md) · [数据访问](data-access.md) | [Event 契约](../plans/event-contract/spec.md) · [IAM 数据](../../src/apps/iam/README.md#数据与存储) |
| 调整连接、环境变量或服务入口 | [配置与启动](configuration.md) | [部署架构](../design/architecture/03-deployment-architecture.md) |
| 设计日志、审计或排查错误 | [运行日志与错误定位](observability.md) | [Ingest 运维入口](../../src/apps/ingest/README.md#运维命令与定位) |
| 验证改动、依赖或容量 | [测试分层与验证](testing.md) · [Ingest 容量规范](../plans/event-contract/performance.md) | [IAM 角色贯通示例](role-management.md) · [安全例外](security-exceptions.md) |

各模块维护自己的业务词汇、接口及数据。平台契约通过[跨语言目录](../../src/packages/README.md#跨语言契约)验证实际消费端。性能数据、架构选型依据和迁移步骤随其所属计划维护。
