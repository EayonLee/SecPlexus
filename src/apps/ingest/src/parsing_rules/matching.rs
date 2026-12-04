//! 原始报文筛选。匹配先于脚本运行，正则在规则准备时编译。

use regex::{Regex, RegexBuilder};
use serde::{Deserialize, Serialize};

/// 原始报文条件组合。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct MatchConditions {
    /// 多行组合方式。
    pub mode: MatchMode,
    /// 空条件接受所有记录。
    pub conditions: Vec<Condition>,
}

/// 条件行之间的关系。
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum MatchMode {
    /// 每一行都需满足。
    All,
    /// 满足任一行即可。
    Any,
}

/// 一个作用于原始报文文本的条件。
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Condition {
    /// 文本或正则比较方式。
    pub operator: MatchOperator,
    /// 展示和保存使用的顺序。
    pub values: Vec<String>,
}

/// 原始报文条件支持的比较方式。
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum MatchOperator {
    /// 任一值出现在报文中。
    Contains,
    /// 所有值均未出现。
    NotContains,
    /// 任一 Rust 正则命中。
    Regex,
}

pub(super) struct Matcher {
    mode: MatchMode,
    conditions: Vec<CompiledCondition>,
}

enum CompiledCondition {
    Text { values: Vec<String>, negate: bool },
    Patterns(Vec<Regex>),
}

impl Matcher {
    pub(super) fn compile(config: Option<&MatchConditions>) -> Result<Self, String> {
        let Some(config) = config else {
            return Ok(Self {
                mode: MatchMode::All,
                conditions: vec![],
            });
        };
        if config.conditions.len() > 20 {
            return Err("match_conditions.conditions".into());
        }
        let mut conditions = Vec::with_capacity(config.conditions.len());
        for (index, condition) in config.conditions.iter().enumerate() {
            let location = format!("match_conditions.conditions.{index}.values");
            if !(1..=10).contains(&condition.values.len()) {
                return Err(location);
            }
            for (item, value) in condition.values.iter().enumerate() {
                if value.is_empty() || value.len() > 256 {
                    return Err(format!("{location}.{item}"));
                }
            }
            conditions.push(match condition.operator {
                MatchOperator::Contains | MatchOperator::NotContains => CompiledCondition::Text {
                    values: condition.values.clone(),
                    negate: matches!(condition.operator, MatchOperator::NotContains),
                },
                MatchOperator::Regex => CompiledCondition::Patterns(
                    condition
                        .values
                        .iter()
                        .enumerate()
                        .map(|(item, pattern)| {
                            RegexBuilder::new(pattern)
                                .size_limit(128 * 1024)
                                .build()
                                .map_err(|_| format!("{location}.{item}"))
                        })
                        .collect::<Result<_, _>>()?,
                ),
            });
        }
        Ok(Self {
            mode: config.mode,
            conditions,
        })
    }

    pub(super) fn matches(&self, message: &str) -> bool {
        if self.conditions.is_empty() {
            return true;
        }
        let mut conditions = self.conditions.iter().map(|condition| match condition {
            CompiledCondition::Text { values, negate } => {
                values.iter().any(|value| message.contains(value)) != *negate
            }
            CompiledCondition::Patterns(patterns) => {
                patterns.iter().any(|pattern| pattern.is_match(message))
            }
        });
        match self.mode {
            MatchMode::All => conditions.all(|result| result),
            MatchMode::Any => conditions.any(|result| result),
        }
    }
}
