# 解析规则命名清单

审查基线为 main 的 `3dda08d`。本次确定中文“解析规则”、英文单数 **Parsing Rule**、复数 **Parsing Rules**。它指可保存、修订、绑定到数据接入的整条定义。字段映射表示源字段与标准字段的对应关系。该术语也见于 [Cortex XSIAM 官方文档](https://docs-cortex.paloaltonetworks.com/r/Cortex-XSIAM/Cortex-XSIAM-3.x-Documentation/Create-Parsing-Rules)。实施顺序见[计划](plan.md)。

## 按归属核对

以下路径中，Go 业务代码相对 `src/apps/ingest/internal`，Web 业务代码相对 `src/apps/web/src/spx`。

| 归属 | 当前写法 | 目标与边界 |
|---|---|---|
| Ingest PostgreSQL | `ingest.parsing_rules`、`ingest.parsing_rule_revisions`、`inputs.parsing_rule_id`、Kafka 执行边界的 `parsing_rule_id / parsing_rule_version` | 已对齐。主表自己的 `id / version / definition`、修订记录的 `version` 有明确表上下文。核对触发器、索引、外键、注释和恢复脚本；当前没有依据重建这两张表。 |
| IAM PostgreSQL 和审计 | `iam.audit_events.target_type` 的 CHECK 包含 `mapping`，列注释写“解析映射”；Go 有 `TargetTypeMapping` | 值统一为 `parsing_rule`，同步常量、写入方、约束、历史记录中该值和标签。按实际初始化与迁移入口验证已有开发库和新库。保持权限键 `ingest.parsing_rule.read/write`。查清事件目录路由目前复用该审计目标的原因，不能把目录读取误称为修改了解析规则。 |
| 路由、handler、DTO | `registerMappings`、`ListMappings / ReadMapping / CreateMapping / UpdateMapping / DeleteMapping / ExtractMapping / ValidateMapping`、修订列表、获取、恢复方法、`model.Mapping / MappingRequest / MappingRevision / MappingListQuery / MappingInputCountsQuery` | 使用 `ParsingRule` 词根。模型目前混在 `model/input.go`，可按归属移至 `model/parsing_rule.go`。主路径 `/api/v1/ingest/parsing-rules` 已对齐。 |
| 数据接入接口 | `/inputs/counts-by-rule`、列表筛选 `?rule=`、绑定校验 `expected_rule_version`；提取试算的来源引用也有 `expected_version` | 跨资源处统一为 `counts-by-parsing-rule`、`parsing_rule_id`、`expected_parsing_rule_version`。解析规则自身更新和恢复所用的 `expected_version` 是资源本身的乐观锁。同步服务层、Web、错误字段及测试请求。 |
| 仓储、sqlc、服务 | `repository.Mapping / CreateMappingParams / ErrMappingInUse`、`mappingFromRow`、`ListMappingPage / MappingInputCounts`、`inputs.sql` 参数 `change_mapping`、`service.RuleStore / SaveRule / PrepareRuleWrite / VerifyRuleSamples` 等 | 整规则类型、方法、参数、接口及测试替身使用 ParsingRule。SQL 文件及查询名作为生成入口；通过 sqlc 重生成代码。`change_mapping` 是 SQL 参数名。 |
| 执行链路 | `normalizer.Mapping`、编译结果的 `Mapping()`、`input.Entry.Mapping`、HTTP/Syslog/Kafka 接入与队列、输入激活和版本装载代码、降级计数及 `rule_version` 日志字段 | 区分规则定义、已编译规则和字段映射。跨对象引用用 `ParsingRule`、`ParsingRuleID`、`ParsingRuleVersion`。在涉及原始定义和运行结果的同一边界明确标注 `CompiledParsingRule`。验证热路径、重载和降级日志只改名称。 |
| Web API、缓存与导航 | `ApiMapping*`、`zMapping*`、`getMapping / listMappingPage / validateMapping` 等、`mappingKey = ["ingest","mappings"]`、`navigation.ts` 的 `title: "mappings"` | 统一 API 类型、函数、Query key、列表刷新、导航标题、选项和可访问名称。现有页面 URL `/ingest/parsing-rules` 正确。 |
| Web 工作流 | 列表、四步向导、分支模型、规则修订，以及数据接入的选择控件、列表筛选、详情和新建向导；角色页也含有 `mapping` 字面量 | 整规则属性、组件、变量、表单上下文和测试 ID 使用 parsingRule。逐处检查用途。`MappingRow`、源字段/标准字段和“添加字段映射”保留字段映射含义。 |
| 中英文词条 | `Mappings` 命名空间，`mappings / selectMapping / inspectMapping / customMapping / copyMapping / createMapping`，规则向导命名空间及权限标签 | 整对象键统一 ParsingRule；共享命名空间内表示字段映射的键按语义保留。权限资源、审计筛选、明细、错误消息与两种语言一起检查。 |
| 事件、查询与部署 | 事件扩展 `metadata.spx.parsing_rule_id / parsing_rule_version` 已规范；字段目录的 `owner: mapping`、`mapping_paths`、`recommended_mapping_paths` 描述字段映射 | 保留事件契约和 ClickHouse 存储语义，校验 Kafka 发布与 ClickHouse 回读。未发现为此次更名而新增环境变量、Kafka 主题或 ClickHouse 表的需要。 |
| 文档与自动化 | Ingest/Web/IAM README、开发指南、活跃规格、审计和权限说明、测试夹具、sqlc 产物。历史计划 `ingest-naming-and-authorization/spec.md` 明确建议整条规则叫 mapping | 新决策作为现行口径；仅在冲突的历史结论旁标注已取代并链接现行规范。检查生成入口、测试断言与外部调用示例，保留历史记录。 |

## 文件改名

| 目录 | 旧文件 → 建议文件 |
|---|---|
| Ingest router、repository | 两个目录各自的 `mappings.go → parsing_rules.go` |
| Ingest handler、repository | 两个目录各自的 `mapping_revisions.go → parsing_rule_revisions.go` |
| Ingest repository | `mappings_integration_test.go → parsing_rules_integration_test.go`、`mapping_metadata_integration_test.go → parsing_rule_metadata_integration_test.go` |
| Ingest repository/queries、sqlcgen | `mappings.sql → parsing_rules.sql`；相应生成 `parsing_rules.sql.go`，同时重生成输入、管理列表等受影响查询及参数 |
| Ingest validation、normalizer | `rule_text.go` 及测试、`rule_verification.go`、`normalizer/rule.go` 使用 `parsing_rule_` 前缀或 `parsing_rule.go`。现有 `service/parsing_rule.go` 及测试名正确。 |
| Web api/ingest、pages | 两个目录的 `mappings.ts(x) → parsing-rules.ts(x)`；两处 `rule-verification/validation` 按实际职责采用 `parsing-rule-verification/validation` |
| Web pages | `mixed-rule-editor / mixed-rule-model / mixed-rule-branch` 使用 `parsing-rule-` 词根；仅真正专用于混合分支的文件加 `mixed`。核对 `rule-catalog / rule-event-type-picker / rule-extraction / rule-field-picker / rule-revisions / use-rule-request`。字段映射行组件 `rule-mapping-rows` 可命名为 `parsing-rule-field-mapping-rows`。 |
| Web tests | `ingest-rule-validation.test.ts → parsing-rule-validation.test.ts`。综合流程 `ingest.spec.ts`、`event-field-coverage.spec.ts` 按原测试范围命名，更新内部调用及断言。 |

混合职责文件按包含的业务符号追踪。以下为基线中实际命中的业务和测试文件，供逐文件复核；出现字段映射或无关库 API 时不构成改名依据。

- `src/apps/iam/` `README.md`、`config.yaml`
- `src/apps/iam/internal/authorization/` `permissions.json`
- `src/apps/iam/internal/enum/` `enum.go`、`target_type_test.go`
- `src/apps/iam/internal/handler/` `errors_test.go`、`server_integration_test.go`
- `src/apps/iam/internal/repository/` `baseline_role_integration_test.go`、`store.go`
- `src/apps/iam/migrations/` `00001_init.sql`
- `src/apps/ingest/` `README.md`
- `src/apps/ingest/internal/bootstrap/` `serve.go`
- `src/apps/ingest/internal/channel/httpchannel/` `handler.go`、`handler_test.go`
- `src/apps/ingest/internal/channel/kafkachannel/` `broker_integration_test.go`、`consumer.go`、`consumer_test.go`
- `src/apps/ingest/internal/channel/syslogchannel/` `channel.go`、`channel_test.go`、`disable_test.go`、`encoding_test.go`
- `src/apps/ingest/internal/handler/` `admin.go`、`admin_diagnostics_test.go`、`extract.go`、`management_lists.go`、`mapping_revisions.go`
- `src/apps/ingest/internal/service/input/` `activation.go`、`entry.go`
- `src/apps/ingest/internal/model/` `input.go`、`management_lists.go`
- `src/apps/ingest/internal/normalizer/` `apply.go`、`bench_test.go`、`branches.go`、`contract.go`、`contract_test.go`、`definition.go`、`definition_test.go`、`encoding_test.go`、`normalizer_test.go`、`process.go`、`rule.go`、`scenarios_test.go`
- `src/apps/ingest/internal/observation/` `store_integration_test.go`
- `src/apps/ingest/internal/service/pipeline/` `deadletter_test.go`、`diagnostics.go`、`input_stats_test.go`、`mixed.go`、`mixed_test.go`、`ocsf_contract_test.go`、`outcome_test.go`、`panic_diagnostics_test.go`、`pipeline.go`、`pipeline_test.go`、`protocol_stats_test.go`、`published_corpus_test.go`、`shutdown_test.go`
- `src/apps/ingest/internal/repository/` `admin_store.go`、`comments_integration_test.go`、`database_integration_test.go`、`input_constraints_integration_test.go`、`input_loader.go`、`input_loader_integration_test.go`、`inputs.go`、`kafka_execution.go`、`management_lists.go`、`management_lists_integration_test.go`、`mapping_metadata_integration_test.go`、`mapping_revisions.go`、`mappings.go`、`mappings_integration_test.go`、`request_validation_integration_test.go`
- `src/apps/ingest/internal/repository/queries/` `inputs.sql`、`kafka_boundaries.sql`、`management_lists.sql`、`mappings.sql`
- `src/apps/ingest/internal/repository/sqlcgen/` `inputs.sql.go`、`kafka_boundaries.sql.go`、`management_lists.sql.go`、`mappings.sql.go`、`models.go`
- `src/apps/ingest/internal/router/` `admin_test.go`、`inputs.go`、`mappings.go`、`perf_test.go`、`routes.go`、`validate_test.go`
- `src/apps/ingest/internal/service/` `parsing_rule.go`、`parsing_rule_test.go`
- `src/apps/ingest/migrations/postgresql/` `00001_init.sql`
- `src/apps/ingest/schema/events/` `catalog.go`、`catalog.json`、`catalog_test.go`、`check_published.py`、`event-contract.json`、`generate.py`
- `src/apps/web/` `README.md`
- `src/apps/web/messages/` `en.json`、`zh-CN.json`
- `src/apps/web/src/app/(secplexus)/ingest/[[...path]]/` `page.tsx`
- `src/apps/web/src/auth/` `permissions.gen.ts`
- `src/apps/web/src/spx/api/ingest/` `event-schema.ts`、`inputs.ts`、`mappings.ts`、`schemas.ts`
- `src/apps/web/src/spx/components/` `ingest-feedback.tsx`、`ingest-section.tsx`
- `src/apps/web/src/spx/iam/` `navigation.ts`、`permission-labels.ts`
- `src/apps/web/src/spx/pages/` `ingest-input-controls.tsx`、`ingest-input-details.tsx`、`ingest-input-wizard.tsx`、`ingest-model.ts`、`ingest-workspace.tsx`、`ingest.tsx`、`mappings.tsx`、`mixed-rule-branch.tsx`、`mixed-rule-editor.tsx`、`mixed-rule-model.ts`、`roles.tsx`、`rule-catalog.ts`、`rule-extraction.tsx`、`rule-field-picker.tsx`、`rule-mapping-rows.tsx`、`rule-revisions.tsx`、`rule-verification.ts`
- `src/apps/web/tests/e2e/` `event-field-coverage.spec.ts`、`ingest.spec.ts`、`run.mjs`
- `src/apps/web/tests/unit/` `api-errors.test.ts`、`ingest-contract.test.ts`、`ingest-rule-validation.test.ts`
- `src/packages/go/iamclient/` `permissions.gen.go`
- `tests/integration/database/` `main.go`
