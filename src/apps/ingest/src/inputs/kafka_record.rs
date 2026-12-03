//! Kafka 原始报文的稳定身份、规则快照与输出顺序。

use serde_json::{Value, json};
use uuid::Uuid;

use crate::events::{Catalog, EventContext, EventError, RuleProvenance};
use crate::{
    ParseError,
    parsing_rules::{CompiledRule, Evaluation},
};

/// 已解码的 Kafka 记录及其稳定位点。
#[derive(Clone, Copy)]
pub struct KafkaRecord<'a> {
    /// broker 分配的主题 UUID，可区分同名重建。
    pub topic_id: Uuid,
    /// 主题内分区编号。
    pub partition: i32,
    /// 该记录的分区位点。
    pub offset: i64,
    /// 平台接收时间，UTC Unix 毫秒。
    pub received_at_ms: i64,
    /// 分帧后的原始报文字节。
    pub message: &'a [u8],
}

/// 当前位点锁定的数据接入和规则版本。
#[derive(Clone, Copy)]
pub struct ParsingContext<'a> {
    /// 数据接入 UUID。
    pub input_id: Uuid,
    /// 执行时快照记录的数据接入名称。
    pub input_name: &'a str,
    /// 数据接入配置代次。
    pub input_revision: i64,
    /// 日志厂商名称。
    pub vendor: &'a str,
    /// 日志产品名称。
    pub product: &'a str,
    /// 匹配规则的 UUID。
    pub rule_id: Uuid,
    /// 执行时规则快照的名称。
    pub rule_name: &'a str,
    /// 匹配规则的乐观版本。
    pub rule_version: i64,
}

/// 待发布的所有输出及来源身份。
#[derive(Debug, PartialEq)]
pub struct NormalizedRecord {
    /// 根据接入、主题和位点派生的可重放标识。
    pub source_record_id: Uuid,
    /// 按原始解析候选位置排列的输出。
    pub outputs: Vec<Output>,
    /// 规则前置条件未匹配。
    pub skipped: bool,
}

/// 一条可独立确认的 Event 或诊断。
#[derive(Debug, PartialEq)]
pub struct Output {
    /// 按来源及候选位置派生的输出标识。
    pub id: Uuid,
    /// Zero-based position in the root output, absent for a record-level failure.
    pub index: Option<usize>,
    /// 已归一化事件或失败原因。
    pub outcome: Outcome,
}

/// 输出的业务类别。
#[derive(Debug, PartialEq)]
pub enum Outcome {
    /// 已通过 OCSF 校验的事件。
    Event(Value),
    /// 整个报文解析失败。
    InvalidRecord(ParseError),
    /// 个别候选未通过 Event 契约。
    InvalidCandidate(EventError),
}

impl NormalizedRecord {
    pub(super) fn invalid(source_record_id: Uuid, error: ParseError) -> Self {
        Self {
            source_record_id,
            outputs: vec![Output {
                id: Uuid::new_v5(&source_record_id, b"spx-kafka-output/v1/record"),
                index: None,
                outcome: Outcome::InvalidRecord(error),
            }],
            skipped: false,
        }
    }
}

impl KafkaRecord<'_> {
    /// 根据来源和 Kafka 位点派生可重放的原始记录 ID。
    pub fn source_id(&self, input_id: Uuid) -> Uuid {
        let source_key = format!(
            "spx-kafka-source/{}/{}/{}/{}",
            input_id, self.topic_id, self.partition, self.offset
        );
        Uuid::new_v5(&Uuid::NAMESPACE_OID, source_key.as_bytes())
    }

    /// 在保存的快照上执行规则，重试时复用来源和候选标识。
    pub fn normalize(
        &self,
        context: ParsingContext<'_>,
        rule: &CompiledRule,
        catalog: &Catalog,
    ) -> NormalizedRecord {
        normalize_record(
            self.source_id(context.input_id),
            self.message,
            self.received_at_ms,
            context,
            rule,
            catalog,
        )
    }
}

pub(super) fn normalize_record(
    source_record_id: Uuid,
    message: &[u8],
    received_at_ms: i64,
    context: ParsingContext<'_>,
    rule: &CompiledRule,
    catalog: &Catalog,
) -> NormalizedRecord {
    let evaluation = std::str::from_utf8(message)
        .map_err(|_| ParseError::InvalidEncoding)
        .and_then(|text| rule.evaluate(text, received_at_ms));
    let candidates = match evaluation {
        Ok(Evaluation::Skipped) => {
            return NormalizedRecord {
                source_record_id,
                outputs: vec![],
                skipped: true,
            };
        }
        Ok(Evaluation::Candidates(candidates)) => candidates,
        Err(error) => return NormalizedRecord::invalid(source_record_id, error),
    };
    let input_id = context.input_id.to_string();
    let outputs = candidates
        .into_iter()
        .enumerate()
        .map(|(index, candidate)| {
            let id = Uuid::new_v5(
                &source_record_id,
                format!("spx-kafka-output/v1/event/{index}").as_bytes(),
            );
            let event = candidate.and_then(|fields| {
                rule.normalize(
                    fields,
                    catalog,
                    EventContext {
                        input_id: &input_id,
                        event_id: &id.to_string(),
                        vendor: context.vendor,
                        product: context.product,
                        rule: Some(RuleProvenance {
                            name: context.rule_name,
                            id: Some(context.rule_id),
                            version: Some(context.rule_version),
                        }),
                        received_at_ms,
                    },
                )
            });
            let outcome = match event {
                Ok(mut event) => {
                    let metadata = &mut event["metadata"]["spx"];
                    metadata["source_record_id"] = json!(source_record_id);
                    metadata["input_name"] = json!(context.input_name);
                    metadata["source_revision"] = json!(context.input_revision);
                    metadata["output_index"] = json!(index);
                    Outcome::Event(event)
                }
                Err(error) => Outcome::InvalidCandidate(error),
            };
            Output {
                id,
                index: Some(index),
                outcome,
            }
        })
        .collect();
    NormalizedRecord {
        source_record_id,
        outputs,
        skipped: false,
    }
}
