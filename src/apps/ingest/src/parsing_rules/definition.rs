//! 从管理入口、内置资源和 Kafka 快照读取的规则定义。

use serde::{Deserialize, Serialize};
use serde_json::Value;

use super::matching::MatchConditions;

/// 规则一次保存和执行所需的完整配置。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct RuleDefinition {
    /// 解析前筛选条件，缺省时接收全部报文。
    #[serde(default)]
    pub match_conditions: Option<MatchConditions>,
    /// 解析方式及其专属参数。
    pub parser: ParserDefinition,
    /// 补充到每个有效候选的固定源字段。
    #[serde(default)]
    pub additional_fields: Vec<AdditionalField>,
    /// 所选标准事件契约。
    pub event_contract_version: String,
    /// 按事件类配置的标准字段映射。
    pub output_mappings: Vec<OutputMapping>,
}

/// 带类型标记的解析器参数。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(tag = "type", rename_all = "snake_case", deny_unknown_fields)]
pub enum ParserDefinition {
    /// 使用 VRL 读取报文并产生有序字段候选。
    Vrl {
        /// 交给官方 VRL 编译器的源码。
        source: String,
    },
}

/// 滤过及解析后可用于映射的固定源字段。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct AdditionalField {
    /// 区分大小写的顶层源字段名。
    pub name: String,
    /// 保留类型的固定值。
    pub value: Literal,
}

/// 事件类输出的目标字段集合。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct OutputMapping {
    /// OCSF 事件类标识。
    pub class_uid: i64,
    /// 要映射的标准字段。
    pub fields: Vec<FieldMapping>,
}

/// 一条映射的来源及缺失策略。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct FieldMapping {
    /// 目录中的标准路径。
    pub target_path: String,
    /// JSON Pointer 源路径，常量映射可以省略。
    pub source_path: Option<String>,
    /// 源字段缺失时才应用。
    pub default: Option<DefaultValue>,
}

/// 缺失字段的取值策略。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(untagged)]
pub enum DefaultValue {
    /// 有类型的固定值。
    Literal(Literal),
    /// 用 UTC 接收时间作为显式兜底。
    Timestamp(TimestampDefault),
}

/// 缺失时间的明确来源。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(tag = "type", rename_all = "snake_case", deny_unknown_fields)]
pub enum TimestampDefault {
    /// UTC Unix 毫秒接收时间。
    ReceivedAt,
}

/// REST 和存储中的规则字面量。数字用文本跨浏览器传递，避免精度损失。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(
    tag = "type",
    content = "value",
    rename_all = "snake_case",
    deny_unknown_fields
)]
pub enum Literal {
    /// 文本。
    String(String),
    /// 有符号 64 位十进制整数。
    Integer(String),
    /// 可表示为有限双精度数值的十进制文本。
    Number(String),
    /// 布尔值。
    Boolean(bool),
}

impl Literal {
    pub(super) fn json(&self) -> Option<Value> {
        match self {
            Self::String(value) => Some(Value::String(value.clone())),
            Self::Integer(value) => value.parse::<i64>().ok().map(Value::from),
            Self::Number(value) => value
                .parse()
                .ok()
                .and_then(serde_json::Number::from_f64)
                .map(Value::Number),
            Self::Boolean(value) => Some(Value::Bool(*value)),
        }
    }
}
