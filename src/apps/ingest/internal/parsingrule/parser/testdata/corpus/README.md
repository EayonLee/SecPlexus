# 解析语料库

这里的每条样本都是一条**公开格式**的报文，用于回归测试与模糊测试种子。

## 为什么单独放语料

解析器的失败几乎都来自"某个厂商的某种写法"：少一个空格、多一层引号、
转义符没配对、字段名大小写不同。只靠手写单元测试覆盖不到这些形态，
而线上一条畸形日志就能让规则静默错位。把语料沉淀成文件后：

- 每次改动解析器都会跑全部语料（`corpus_test.go`），形态回归立刻暴露；
- 同一批样本同时是 Go 原生模糊测试的种子（`fuzz_test.go`），
  变异库会在此基础上生成更恶劣的输入；
- 同一解析参数下的新样本追加到对应文件即可。新增文件时，把文件名和参数登记到 [corpusVariants](../../corpus_test.go)，回归和模糊测试都从这份清单读取。

## 为什么放在 `testdata/` 而不是仓库根 `tests/`

Go 工具链把包内名为 `testdata` 的目录**整体忽略**（不参与 build、vet、lint、覆盖率统计），
这是 Go 官方的测试夹具约定，编译器与 `go/*/testdata` 规则都依赖它：
外部测试数据不污染构建产物，也不会被误当成包代码。

仓库根的 `tests/integration/` 负责跨模块集成，浏览器用例随 Web 维护在
`src/apps/web/tests/e2e/`。两者通过根命令运行，包内测试直接读取本目录的语料。

因此本仓库的约定是：

| 位置 | 放什么 | 谁来跑 |
|---|---|---|
| `<package>/testdata/` | 该包测试用的纯数据（语料、fuzz 种子、期望输出） | `go test` |
| `tests/integration/` | 需要真实依赖的集成脚本，事件存储用例还需 ClickHouse | `make integration` |
| `src/apps/web/tests/e2e/` | 浏览器端到端流程 | `make test-e2e` |

`testdata/fuzz/<FuzzName>/` 是 `go test -fuzz` 自动写入的**回归语料**：
模糊测试一旦发现失败输入就存到这里，之后每次普通 `go test` 都会重跑它。

## 目录约定

```
corpus/<variant>.txt     每行一条样本，文件名对应 corpusVariants
```

## 来源与许可

语料只收录**格式规范里公开的写法**与**按公开规范自行构造**的样本，
不复制任何厂商文档原文。FortiGate 样本依照 [FortiOS CEF 流量日志字段定义](https://docs.fortinet.com/document/fortigate/7.0.8/fortios-log-message-reference/949981/traffic-log-support-for-cef) 自行构造，使用文档保留地址与虚构内容。若要从开源数据集导样本（见下），在本 README 中按语料文件注明来源、许可与获取日期。解析器会把样本文件中的每个非空行作为报文读取。

可用的公开数据集（按需导入，注意各自许可）：

| 数据集 | 内容 | 链接 |
|---|---|---|
| Loghub | 真实系统日志（HDFS/Linux/Apache/OpenSSH/Zookeeper/Windows 等） | https://github.com/logpai/loghub |
| Azure Sentinel Sample Data | SIEM 场景样本（ASIM 模式） | https://github.com/Azure/Azure-Sentinel/tree/master/Sample%20Data |
| OCSF schema events | OCSF 事件的标准形状，用于校验我们产出的信封 | https://github.com/ocsf/ocsf-schema/tree/main/events |
| panw-fw-samples | PAN-OS 防火墙样本（合成） | https://github.com/daveherrald/panw-fw-samples |
| log-zoo | 多厂商原始日志合集 | https://github.com/sva-s1/log-zoo |

导入时用脚本裁剪成小样本（单条 ≤ 4 KiB），避免把数 GB 数据集带进仓库。

## 新增样本的要求

1. 必须是该格式**合法**的报文（能解析成功）；
2. 覆盖一种真实写法差异（不同时间格式、缺失字段、转义、大小写）；
3. 单文件一行一条，便于按行读取。
