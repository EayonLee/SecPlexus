# 天眼解析规则的回归样本

Ingest 内置规则包维护成对的脱敏输入和独立审定的预期结果。每对文件回答一个可验证的问题，例如 DNS 查询省略响应码、DNS 成功响应保留数值 0。CI 对回放结果和锁定的上游契约分别执行检查。[迁移需求](spec.md)

## 上游项目如何验证

| 项目 | 可借鉴的做法 |
|---|---|
| Go | Go 工具在发现包时忽略名为 `testdata` 的目录，测试可从中读取辅助文件。文件布局与内容断言由测试包负责。[Go 命令文档](https://pkg.go.dev/cmd/go#hdr-Test_packages) |
| Elastic Integrations | 每个数据流在 `_dev/test/pipeline/` 放代表性日志和同名加 `-expected.json` 的期望文档，可另配测试参数。普通测试比较输出；显式生成选项会重写预期，官方要求审查变更以防回归被接受。[官方测试示例](https://www.elastic.co/blog/review-testing-methods-for-elastic-integrations-using-the-elastic-package-tool) · [生成与审查说明](https://www.elastic.co/docs/extend/integrations/tips-for-building) |
| Wazuh | `wazuh-logtest -U` 对一条输入核对规则 ID、告警等级和解码器名称，三项匹配返回退出码 0。对 SecPlexus，对应的业务断言是命中哪个分支、生成哪类事件，以及该类事件的字段取值。[Wazuh 工具参考](https://documentation.wazuh.com/current/user-manual/reference/tools/wazuh-logtest.html) |

## 文件归属与评审

目录为 `src/apps/ingest/schema/parsing_rules/testdata/skyeye/<format>/`。按输入线格式分目录，Kafka JSON 使用 `kafka-json/`，NDS V4 Syslog 使用 `syslog-kv/`。同一用例使用固定英文短名，如 `dns-response-noerror.input.log` 与 `dns-response-noerror.expected.json`。负例也按观察点命名，如 `unknown-envelope`。现有解析器语料用于测试通用语法，内置规则测试则可读取发布的解析定义。[现有语法语料](https://github.com/EayonLee/SecPlexus/blob/80e187420472c7b5430c62fe2ab4bc3c5d5314a7/src/apps/ingest/internal/parsingrule/parser/testdata/corpus/README.md)

- **输入**每文件保存一条完整报文的原始字节，含决定分支的外层封装。用安全替代值保留嵌套结构、编码、数组顺序、空值和大整数拼写。复核嵌套正文与可解码字段后才纳入用例；只有内层对象的材料仅可证明内部字段结构。[迁移需求](spec.md)
- **预期**由审阅者根据该条脱敏报文、已确认的设备字段语义及平台锁定的 OCSF 目录独立核对。成功用例写明预期分支、事件数量、标准类及字段的 JSON 类型和值，另列必须缺失的路径；未命中用例断言没有业务分支命中，并核对平台现行的基础事件回退与 no_matching_branch 诊断。对生成的事件标识、接收时间等运行值按契约检查类型、格式或范围。期望变更须能指明对应的源语义或契约变化。[字段和值的语义准入](spec.md#字段和值的语义准入) · [平台事件契约](../../../src/apps/ingest/schema/events/event-contract.json)
- **例子**为 `dns-response-noerror` 写明类 4003，`rcode_id` 为 JSON 数字 0；在 `dns-query` 中 断言该路径缺失。二者共用解码器，能分别检出吞掉零值和擅自补零两种错误。[RFC 1035 §4.1.1](https://www.rfc-editor.org/rfc/rfc1035#section-4.1.1) · [迁移需求](spec.md)

## CI 判定

1. 在内置规则包的 Go 测试中枚举同目录全部文件对。缺少任何一侧、发布分支缺少覆盖或预期文件不能解码时，测试失败。每条输入按字节送入发布规则的正常执行入口，每条用例独立运行。每规则可保存 50 条样本的界面限制不截断回归集。[迁移需求](spec.md)
2. 比较稳定字段时保留数值精度，检查类型、数组顺序及字段存在性。针对有争议的取值同时验证应选来源与应缺字段。差异报告列出格式、用例、分支与字段路径。CI 仅读取期望文件；输出变化时由评审者查明原因，再决定修规则或修改已审定的预期。[Elastic 期望文件审查说明](https://www.elastic.co/docs/extend/integrations/tips-for-building)
3. 从 Ingest 模块目录运行 `go test ./schema/parsing_rules` 检查 Kafka 规则的确定性回放。用 `go test -tags integration ./schema/parsing_rules -run TestNDSSyslogWire` 检查 UDP 和 TCP 线格式。仓库根目录的 `make integration ARGS="--clickhouse"` 对已安装的 Kafka 和 Syslog 模板运行真实接收、Kafka 发布及 ClickHouse 回读。发布结论分别记录两层结果及尚待验证的变体。[仓库测试分层](../../development/testing.md) · [迁移验收](spec.md#网络协议验收示例)
