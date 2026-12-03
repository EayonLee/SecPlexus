//! 解析规则定义、执行、样例验证和内置资源。

pub(crate) mod builtin;
mod definition;
mod mapping;
mod matching;
mod parser;
pub(crate) mod preview;
mod vrl;

pub use definition::{
    AdditionalField, DefaultValue, FieldMapping, Literal, OutputMapping, ParserDefinition,
    RuleDefinition, TimestampDefault,
};
pub use mapping::{CompiledRule, Evaluation, HttpEvidence, ParsedFields, RuleCompileError};
pub use matching::{Condition, MatchConditions, MatchMode, MatchOperator};

pub use parser::{
    CompileDiagnostic, CompileError, CompiledParser, ParseError, ParseLimits, ParseOutcome,
};

/// 返回指定内置规则的当前权威配置，供 CLI 和真实语料验收使用。
pub fn builtin_definition(id: uuid::Uuid) -> Option<RuleDefinition> {
    builtin::RULES
        .iter()
        .find(|rule| rule.id == id)
        .map(builtin::BuiltinRule::definition)
}
