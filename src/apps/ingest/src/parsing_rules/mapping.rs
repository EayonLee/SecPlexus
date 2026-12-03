//! 一份规则编译一次，匹配、解析和映射由在线及预览调用方共享。

use std::collections::{BTreeMap, BTreeSet};

use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use thiserror::Error;

use super::definition::{DefaultValue, RuleDefinition};
use super::matching::Matcher;
use super::{CompileError, CompiledParser, ParseError, ParseLimits, ParseOutcome};
use crate::events::{Catalog, EventContext, EventError};

/// 无法准备规则时对应的配置位置或脚本诊断。
#[derive(Debug, Error)]
pub enum RuleCompileError {
    /// 规则的配置字段无效。
    #[error("Invalid rule definition field {0}")]
    Definition(String),
    /// 解析器编译失败。
    #[error("Could not compile parsing script")]
    Script(#[from] CompileError),
}

/// 由解析器和补充字段产生的一个字段候选。
#[derive(Debug, Serialize)]
pub struct ParsedFields {
    /// 解析器声明的标准类，单输出规则可由映射确定。
    pub class_uid: Option<i64>,
    /// 保留原有类型的源字段。
    pub fields: Map<String, Value>,
    /// 原始 HTTP 报文中的正文路径。仅作为原文查看定位。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub http_evidence: Option<HttpEvidence>,
}

/// 设备以 JSON 上报的请求和响应正文在来源记录中的位置。
#[derive(Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct HttpEvidence {
    /// 请求正文的 JSON Pointer。
    pub request_body_path: Option<String>,
    /// 响应正文的 JSON Pointer。
    pub response_body_path: Option<String>,
    /// 设备明确标记的请求正文证据范围。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub request_body_status: Option<HttpBodyStatus>,
    /// 设备明确标记的响应正文证据范围。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub response_body_status: Option<HttpBodyStatus>,
}

/// 设备明确提供的正文状态，不能从标准正文长度推断。
#[derive(Debug, Deserialize, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum HttpBodyStatus {
    /// 设备上报的正文已截断。
    Truncated,
    /// 设备只上报了正文摘要。
    Summary,
}

/// 记录匹配结果和每个候选的解析结果。
pub enum Evaluation {
    /// 未通过解析前条件。
    Skipped,
    /// 有序字段候选。坏候选仍占其原位置。
    Candidates(Vec<Result<ParsedFields, EventError>>),
}

/// 预先校验并编译的规则。每个报文共享同一实例。
pub struct CompiledRule {
    matcher: Matcher,
    parser: CompiledParser,
    additional_fields: Map<String, Value>,
    mappings: BTreeMap<i64, Vec<CompiledField>>,
    message_bytes: usize,
    output_bytes: usize,
}

struct CompiledField {
    target: Vec<String>,
    source: Option<String>,
    default: Option<CompiledDefault>,
}
enum CompiledDefault {
    Literal(Value),
    ReceivedAt,
}

impl CompiledRule {
    /// 准备草稿。字段预览允许暂时未配置映射，标准事件输出会提供稳定的诊断。
    pub fn compile(
        definition: &RuleDefinition,
        catalog: &Catalog,
        limits: ParseLimits,
    ) -> Result<Self, RuleCompileError> {
        let invalid = RuleCompileError::Definition;
        if definition.event_contract_version != catalog.contract_version() {
            return Err(invalid("event_contract_version".into()));
        }
        if definition.additional_fields.len() > 64 {
            return Err(invalid("additional_fields".into()));
        }
        if definition.output_mappings.len() > 32 {
            return Err(invalid("output_mappings".into()));
        }
        let matcher = Matcher::compile(definition.match_conditions.as_ref()).map_err(invalid)?;
        let mut additional_fields = Map::new();
        for (index, field) in definition.additional_fields.iter().enumerate() {
            let key = &field.name;
            if key.is_empty()
                || key.len() > 128
                || key.trim() != key
                || key.chars().any(char::is_control)
                || additional_fields.contains_key(key)
            {
                return Err(invalid(format!("additional_fields.{index}.name")));
            }
            let value = field
                .value
                .json()
                .ok_or_else(|| invalid(format!("additional_fields.{index}.value")))?;
            additional_fields.insert(key.clone(), value);
        }
        if Value::Object(additional_fields.clone()).to_string().len() > limits.script_bytes.get() {
            return Err(invalid("additional_fields".into()));
        }
        let mut mappings = BTreeMap::new();
        for (index, mapping) in definition.output_mappings.iter().enumerate() {
            if mappings.contains_key(&mapping.class_uid)
                || !catalog.supports_class(mapping.class_uid)
            {
                return Err(invalid(format!("output_mappings.{index}.class_uid")));
            }
            if mapping.fields.len() > 256 {
                return Err(invalid(format!("output_mappings.{index}.fields")));
            }
            let mut paths = BTreeSet::new();
            let mut fields = Vec::with_capacity(mapping.fields.len());
            for (field_index, field) in mapping.fields.iter().enumerate() {
                let position = format!("output_mappings.{index}.fields.{field_index}");
                let target = field.target_path.as_str();
                if !catalog.allows_mapping(mapping.class_uid, target)
                    || paths.iter().any(|previous: &&str| {
                        *previous == target
                            || nested_below(previous, target)
                            || nested_below(target, previous)
                    })
                {
                    return Err(invalid(format!("{position}.target_path")));
                }
                paths.insert(target);
                if field
                    .source_path
                    .as_deref()
                    .is_some_and(|source| !valid_pointer(source))
                    || (field.source_path.is_none() && field.default.is_none())
                {
                    return Err(invalid(format!("{position}.source_path")));
                }
                let default = match &field.default {
                    Some(DefaultValue::Literal(value)) => {
                        let value = value
                            .json()
                            .filter(|value| catalog.valid_mapping(mapping.class_uid, target, value))
                            .ok_or_else(|| invalid(format!("{position}.default")))?;
                        Some(CompiledDefault::Literal(value))
                    }
                    Some(DefaultValue::Timestamp(_)) if target == "time" => {
                        Some(CompiledDefault::ReceivedAt)
                    }
                    Some(DefaultValue::Timestamp(_)) => {
                        return Err(invalid(format!("{position}.default")));
                    }
                    None => None,
                };
                fields.push(CompiledField {
                    target: target.split('.').map(str::to_owned).collect(),
                    source: field.source_path.clone(),
                    default,
                });
            }
            mappings.insert(mapping.class_uid, fields);
        }
        let parser = CompiledParser::compile(&definition.parser, limits)?;
        Ok(Self {
            matcher,
            parser,
            additional_fields,
            mappings,
            message_bytes: limits.message_bytes.get(),
            output_bytes: limits.output_bytes.get(),
        })
    }

    /// 判断原始报文条件，不运行脚本。
    pub fn matches(&self, message: &str) -> Result<bool, ParseError> {
        if message.len() > self.message_bytes {
            return Err(ParseError::MessageTooLarge);
        }
        Ok(self.matcher.matches(message))
    }

    /// 对已分帧文本依次匹配、解析并应用补充字段。
    pub fn evaluate(&self, message: &str, received_at_ms: i64) -> Result<Evaluation, ParseError> {
        if !self.matches(message)? {
            return Ok(Evaluation::Skipped);
        }
        let mut remaining = self.output_bytes;
        let mut results = Vec::new();
        for candidate in self.parser.parse(message, received_at_ms)? {
            let parsed = self.fields(candidate);
            if let Ok(value) = &parsed {
                remaining = remaining
                    .checked_sub(
                        serde_json::to_vec(value)
                            .map_err(|_| ParseError::InvalidOutput)?
                            .len(),
                    )
                    .ok_or(ParseError::OutputTooLarge)?;
            }
            results.push(parsed);
        }
        Ok(Evaluation::Candidates(results))
    }

    fn fields(&self, candidate: ParseOutcome) -> Result<ParsedFields, EventError> {
        let ParseOutcome::Candidate(Value::Object(mut candidate)) = candidate else {
            return Err(EventError::InvalidCandidate);
        };
        let class_uid = candidate
            .remove("class_uid")
            .map(|value| {
                value
                    .as_i64()
                    .ok_or_else(|| EventError::InvalidField("class_uid".into()))
            })
            .transpose()?;
        let Some(Value::Object(mut fields)) = candidate.remove("fields") else {
            return Err(EventError::InvalidField("fields".into()));
        };
        let http_evidence = candidate
            .remove("http_evidence")
            .map(|value| {
                let evidence = serde_json::from_value::<HttpEvidence>(value)
                    .map_err(|_| EventError::InvalidField("http_evidence".into()))?;
                let paths = [
                    evidence.request_body_path.as_deref(),
                    evidence.response_body_path.as_deref(),
                ];
                let empty = paths.iter().all(Option::is_none)
                    && evidence.request_body_status.is_none()
                    && evidence.response_body_status.is_none();
                if empty || !paths.into_iter().flatten().all(valid_pointer) {
                    return Err(EventError::InvalidField("http_evidence".into()));
                }
                Ok(evidence)
            })
            .transpose()?;
        if !candidate.is_empty() {
            return Err(EventError::InvalidCandidate);
        }
        for (key, value) in &self.additional_fields {
            if fields.contains_key(key) {
                return Err(EventError::FieldConflict(key.clone()));
            }
            fields.insert(key.clone(), value.clone());
        }
        Ok(ParsedFields {
            class_uid,
            fields,
            http_evidence,
        })
    }

    /// 根据声明的类投影标准字段并通过统一事件校验。
    pub fn normalize(
        &self,
        candidate: ParsedFields,
        catalog: &Catalog,
        context: EventContext<'_>,
    ) -> Result<Value, EventError> {
        let class_uid = candidate
            .class_uid
            .or_else(|| {
                (self.mappings.len() == 1)
                    .then(|| self.mappings.first_key_value().map(|(id, _)| *id))
                    .flatten()
            })
            .ok_or_else(|| EventError::MissingField("class_uid".into()))?;
        let mapping = self
            .mappings
            .get(&class_uid)
            .ok_or(EventError::UnknownClass)?;
        let source = Value::Object(candidate.fields);
        let mut event = Map::new();
        event.insert("class_uid".into(), Value::from(class_uid));
        for entry in mapping {
            let value = entry
                .source
                .as_deref()
                .and_then(|path| source.pointer(path))
                .cloned()
                .or_else(|| {
                    entry.default.as_ref().map(|rule| match rule {
                        CompiledDefault::Literal(value) => value.clone(),
                        CompiledDefault::ReceivedAt => Value::from(context.received_at_ms),
                    })
                });
            if let Some(value) = value {
                let mut object = &mut event;
                for segment in &entry.target[..entry.target.len() - 1] {
                    object = object
                        .entry(segment.clone())
                        .or_insert_with(|| Value::Object(Map::new()))
                        .as_object_mut()
                        .expect("compiled target paths cannot overlap");
                }
                object.insert(
                    entry
                        .target
                        .last()
                        .expect("catalog path is non-empty")
                        .clone(),
                    value,
                );
            }
        }
        let mut event = catalog.normalize(Value::Object(event), context)?;
        if let Some(evidence) = candidate.http_evidence {
            if class_uid != 4002 {
                return Err(EventError::InvalidField("http_evidence".into()));
            }
            event["metadata"]["spx"]["http_evidence"] =
                serde_json::to_value(evidence).expect("HTTP evidence paths are serializable");
        }
        Ok(event)
    }
}

fn nested_below(path: &str, parent: &str) -> bool {
    path.strip_prefix(parent)
        .is_some_and(|suffix| suffix.starts_with('.'))
}

fn valid_pointer(path: &str) -> bool {
    path.starts_with('/')
        && path.len() <= 512
        && path
            .split('~')
            .skip(1)
            .all(|part| part.starts_with(['0', '1']))
}
