# Ingest 内部目录分层

状态：已实施。验收范围见[实施计划](plan.md#验证结果)。

维护者从模块一级目录识别职责，从层内的资源名定位具体实现。Ingest 的 `internal/` 一级目录限定为现有十个基础位置：bootstrap、config、connection、enum、handler、model、repository、router、service、testutil。模块根的 cmd、schema、migrations 继续分别拥有命令、发布契约和数据库迁移。此范围仅涉及 Ingest。

[原规格](../go-module-layout/spec.md)给 Ingest 保留了四个一级业务包。[天眼设备计划](../skyeye-log-migration/plan.md)又单列了内置规则。此次调整将这些职责放回所属层，具体分解见[实施计划](plan.md)。沿用 [Go 官方模块组织指南](https://go.dev/doc/modules/layout)的私有实现边界，十个基础位置是 SecPlexus 的工程约定。

运行和验收沿用现有接口、配置、规则标识、数据定义和设备协议。接入刷新继续按快照切换；发布确认、事件写入与位移提交分别在原有成功边界执行。目录迁移不需要新表、数据迁移、额外查询或运行时缓存。
