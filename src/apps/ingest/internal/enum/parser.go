package enum

// ParserType 标识规则使用的解析器，持久化值与规则 JSON 和数据库约束一致。
type ParserType string

// ParserVRL 使用官方 Vector Remap Language 引擎。
const ParserVRL ParserType = "vrl"
