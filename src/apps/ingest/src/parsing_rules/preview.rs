//! 草稿试算和 CLI 通过在线执行器验证样例。

use std::{collections::BTreeSet, sync::Arc};

use chrono::Utc;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use tokio::sync::Semaphore;
use uuid::Uuid;

use super::CompileError;
use super::{
    AdditionalField, CompiledRule, Evaluation, MatchConditions, ParserDefinition, RuleCompileError,
    RuleDefinition, matching::Matcher, parser::CompileDiagnostic,
};
use crate::{
    ParseError, ParseLimits,
    events::{Catalog, EventContext, RuleProvenance},
};

/// 规则解析后，是否继续生成标准事件。
#[derive(Clone, Copy)]
pub enum PreviewPhase {
    /// 展示解析器返回的候选字段。
    Fields,
    /// 执行完整映射和标准化。
    Events,
}

#[derive(Deserialize)]
#[serde(tag = "phase", rename_all = "snake_case", deny_unknown_fields)]
pub(crate) enum PreviewInput {
    Match {
        match_conditions: Option<MatchConditions>,
        samples: Vec<String>,
    },
    Fields {
        match_conditions: Option<MatchConditions>,
        parser: ParserDefinition,
        additional_fields: Vec<AdditionalField>,
        samples: Vec<String>,
    },
    Events(EventPreviewInput),
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct EventPreviewInput {
    pub(crate) definition: RuleDefinition,
    pub(crate) samples: Vec<String>,
    #[serde(default)]
    pub(crate) name: String,
    #[serde(default)]
    pub(crate) vendor_name: String,
    #[serde(default)]
    pub(crate) product_name: String,
    #[serde(skip)]
    pub(crate) provenance: Option<(Uuid, i64)>,
}

pub(crate) enum PreviewError {
    Invalid,
    TooLarge,
    Unavailable,
}

#[derive(Default, Serialize)]
pub(crate) struct PreviewResult {
    pub(crate) verified: bool,
    pub(crate) compile_diagnostics: Vec<CompileDiagnostic>,
    pub(crate) invalid_field: Option<String>,
    pub(crate) samples: Vec<SampleResult>,
    /// 声明但没有样例产生有效事件的类，按映射配置顺序。
    pub(crate) uncovered_class_uids: Vec<i64>,
}

/// 一条样例的标准事件、源字段或诊断。
#[derive(Default, Serialize)]
pub struct SampleResult {
    /// 已通过校验的标准事件。
    pub events: Vec<Value>,
    /// 样例级或候选级诊断。
    pub diagnostics: Vec<Value>,
    /// 候选的源字段概览。
    pub candidates: Vec<SampleCandidate>,
    /// 原文条件不匹配。
    pub skipped: bool,
}

/// 解析阶段的候选字段预览。
#[derive(Serialize)]
pub struct SampleCandidate {
    /// 在解析器输出中的原始位置。
    pub index: usize,
    /// 解析器声明的标准类。
    pub class_uid: Option<i64>,
    /// 安全传输的字段路径、类型和值。
    pub fields: Vec<SampleField>,
}

/// 一个源字段的只读预览。
#[derive(Serialize)]
pub struct SampleField {
    /// RFC 6901 源路径。
    pub path: String,
    /// 运行时实际 JSON 类型。
    pub value_type: &'static str,
    /// 源值的文本表达，保留整数精度。
    pub display: String,
}

/// 运行和展示一条样例。样例索引用于派生稳定预览 ID。
pub fn render_sample(
    catalog: &Catalog,
    rule: &CompiledRule,
    message: &str,
    context: EventContext<'_>,
    sample_index: usize,
    phase: PreviewPhase,
) -> SampleResult {
    let mut result = SampleResult::default();
    match rule.evaluate(message, context.received_at_ms) {
        Err(code) => result.diagnostics.push(json!({"code": code})),
        Ok(Evaluation::Skipped) => result.skipped = true,
        Ok(Evaluation::Candidates(candidates)) => {
            for (index, candidate) in candidates.into_iter().enumerate() {
                let fields = match candidate {
                    Ok(fields) => fields,
                    Err(issue) => {
                        result
                            .diagnostics
                            .push(json!({"index": index, "issue": issue}));
                        continue;
                    }
                };
                {
                    let mut preview = Vec::new();
                    for (name, value) in &fields.fields {
                        append_field(&mut preview, &format!("/{}", escape(name)), value);
                    }
                    result.candidates.push(SampleCandidate {
                        index,
                        class_uid: fields.class_uid,
                        fields: preview,
                    });
                }
                if matches!(phase, PreviewPhase::Fields) {
                    continue;
                }
                let id = Uuid::new_v5(
                    &Uuid::NAMESPACE_OID,
                    format!("spx-preview/{sample_index}/{index}").as_bytes(),
                )
                .to_string();
                match rule.normalize(
                    fields,
                    catalog,
                    EventContext {
                        event_id: &id,
                        ..context
                    },
                ) {
                    Ok(event) => result.events.push(event),
                    Err(issue) => result
                        .diagnostics
                        .push(json!({"index": index, "issue": issue})),
                }
            }
        }
    }
    result
}

fn escape(segment: &str) -> String {
    segment.replace('~', "~0").replace('/', "~1")
}

fn append_field(fields: &mut Vec<SampleField>, path: &str, value: &Value) {
    if fields.len() >= 512 {
        return;
    }
    let value_type = match value {
        Value::Null => "null",
        Value::Bool(_) => "boolean",
        Value::Number(n) if n.is_i64() || n.is_u64() => "integer",
        Value::Number(_) => "number",
        Value::String(_) => "string",
        Value::Array(_) => "array",
        Value::Object(_) => "object",
    };
    let display = match value {
        Value::Object(values) => format!("{{{}}}", values.len()),
        Value::Array(values) => format!("[{}]", values.len()),
        Value::String(value) => value.clone(),
        scalar => scalar.to_string(),
    };
    fields.push(SampleField {
        path: path.into(),
        value_type,
        display,
    });
    match value {
        Value::Object(values) => {
            for (key, value) in values {
                append_field(fields, &format!("{path}/{}", escape(key)), value);
            }
        }
        Value::Array(values) => {
            for (index, value) in values.iter().enumerate() {
                append_field(fields, &format!("{path}/{index}"), value);
            }
        }
        _ => {}
    }
}

/// 预览有独立并发预算，保存也重新执行完整定义。
pub(crate) async fn evaluate(
    input: PreviewInput,
    catalog: &Arc<Catalog>,
    limits: ParseLimits,
    slots: &Arc<Semaphore>,
) -> Result<PreviewResult, PreviewError> {
    let samples = match &input {
        PreviewInput::Match { samples, .. } | PreviewInput::Fields { samples, .. } => samples,
        PreviewInput::Events(input) => {
            if input.name.trim().chars().count() > 100
                || input.vendor_name.trim().chars().count() > 120
                || input.product_name.trim().chars().count() > 120
            {
                return Err(PreviewError::Invalid);
            }
            &input.samples
        }
    };
    if !(1..=50).contains(&samples.len()) || samples.iter().any(|sample| sample.trim().is_empty()) {
        return Err(PreviewError::Invalid);
    }
    let permit = slots
        .clone()
        .try_acquire_owned()
        .map_err(|_| PreviewError::Unavailable)?;
    let catalog = catalog.clone();
    tokio::task::spawn_blocking(move || {
        let _permit = permit;
        evaluate_in_slot(input, &catalog, limits)
    })
    .await
    .map_err(|_| PreviewError::Unavailable)?
}

// 在阻塞线程中编译、执行。仅完整事件预览使用来源元信息和 OCSF 映射。
fn evaluate_in_slot(
    input: PreviewInput,
    catalog: &Catalog,
    limits: ParseLimits,
) -> Result<PreviewResult, PreviewError> {
    let mut result = PreviewResult::default();
    let (input, phase) = match input {
        PreviewInput::Match {
            match_conditions,
            samples,
        } => {
            let matcher = match Matcher::compile(match_conditions.as_ref()) {
                Ok(matcher) => matcher,
                Err(path) => {
                    result.invalid_field = Some(path);
                    return Ok(result);
                }
            };
            result.samples = samples
                .iter()
                .map(|sample| {
                    oversized_sample(sample, limits.message_bytes.get()).unwrap_or_else(|| {
                        SampleResult {
                            skipped: !matcher.matches(sample),
                            ..SampleResult::default()
                        }
                    })
                })
                .collect();
            result.verified = result
                .samples
                .iter()
                .all(|sample| sample.diagnostics.is_empty());
            return Ok(result);
        }
        PreviewInput::Events(input) => (input, PreviewPhase::Events),
        PreviewInput::Fields {
            parser,
            match_conditions,
            additional_fields,
            samples,
        } => (
            EventPreviewInput {
                definition: RuleDefinition {
                    parser,
                    match_conditions,
                    additional_fields,
                    event_contract_version: catalog.contract_version().to_owned(),
                    output_mappings: vec![],
                },
                samples,
                name: String::new(),
                vendor_name: String::new(),
                product_name: String::new(),
                provenance: None,
            },
            PreviewPhase::Fields,
        ),
    };

    let rule = match CompiledRule::compile(&input.definition, catalog, limits) {
        Ok(rule) => rule,
        Err(RuleCompileError::Definition(path)) => {
            result.invalid_field = Some(if matches!(phase, PreviewPhase::Events) {
                format!("definition.{path}")
            } else {
                path
            });
            return Ok(result);
        }
        Err(RuleCompileError::Script(CompileError::InvalidScript(diagnostics))) => {
            result.compile_diagnostics = diagnostics;
            return Ok(result);
        }
        Err(RuleCompileError::Script(CompileError::ScriptTooLarge)) => {
            return Err(PreviewError::TooLarge);
        }
    };
    let context = EventContext {
        input_id: "preview",
        event_id: "",
        vendor: input.vendor_name.trim(),
        product: input.product_name.trim(),
        received_at_ms: Utc::now().timestamp_millis(),
        rule: Some(RuleProvenance {
            name: input.name.trim(),
            id: input.provenance.map(|(id, _)| id),
            version: input.provenance.map(|(_, version)| version),
        }),
    };
    result.samples = input
        .samples
        .iter()
        .enumerate()
        .map(|(index, sample)| {
            oversized_sample(sample, limits.message_bytes.get())
                .unwrap_or_else(|| render_sample(catalog, &rule, sample, context, index, phase))
        })
        .collect();
    let has_output = match phase {
        PreviewPhase::Fields => result
            .samples
            .iter()
            .any(|sample| !sample.candidates.is_empty()),
        PreviewPhase::Events => {
            let covered: BTreeSet<_> = result
                .samples
                .iter()
                .flat_map(|sample| &sample.events)
                .filter_map(|event| event["class_uid"].as_i64())
                .collect();
            result.uncovered_class_uids = input
                .definition
                .output_mappings
                .iter()
                .map(|mapping| mapping.class_uid)
                .filter(|class_uid| !covered.contains(class_uid))
                .collect();
            !covered.is_empty()
        }
    };
    result.verified = has_output
        && result
            .samples
            .iter()
            .all(|sample| sample.diagnostics.is_empty());
    Ok(result)
}

fn oversized_sample(sample: &str, limit: usize) -> Option<SampleResult> {
    (sample.len() > limit).then(|| SampleResult {
        diagnostics: vec![json!({
            "code": ParseError::MessageTooLarge,
            "actual": sample.len(),
            "limit": limit
        })],
        ..SampleResult::default()
    })
}

#[cfg(test)]
mod tests {
    use std::num::NonZeroUsize;

    use super::*;

    #[tokio::test]
    async fn reports_declared_classes_without_valid_sample_events_without_blocking_save() {
        let input = serde_json::from_value(json!({
            "phase": "events",
            "name": "Gateway",
            "vendor_name": "Example",
            "product_name": "Web gateway",
            "definition": {
                "parser": {"type":"vrl", "source":". = {\"class_uid\": 4002, \"fields\": {\"path\": \"/portal\"}}"},
                "event_contract_version": "v1",
                "output_mappings": [
                    {"class_uid": 4003, "fields": []},
                    {"class_uid": 4002, "fields": [
                        {"target_path":"activity_id","default":{"type":"integer","value":"6"}},
                        {"target_path":"severity_id","default":{"type":"integer","value":"0"}},
                        {"target_path":"time","default":{"type":"received_at"}},
                        {"target_path":"http_request.url.path","source_path":"/path"}
                    ]},
                    {"class_uid": 4001, "fields": []}
                ]
            },
            "samples": ["{\"message\":\"example\"}"]
        })).unwrap();
        let result = evaluate(
            input,
            &Arc::new(Catalog::embedded().unwrap()),
            ParseLimits::for_message_limit(NonZeroUsize::new(1024).unwrap()),
            &Arc::new(Semaphore::new(1)),
        )
        .await
        .ok()
        .unwrap();
        assert!(
            result.verified,
            "{}",
            serde_json::to_value(&result).unwrap()
        );
        assert_eq!(
            serde_json::to_value(&result).unwrap()["uncovered_class_uids"],
            json!([4003, 4001])
        );
    }
}
