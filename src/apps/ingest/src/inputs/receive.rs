//! 协议接收、事件归一化、Kafka 发布及确认。

use std::{sync::Arc, time::Duration};

use chrono::Utc;
use rdkafka::{
    ClientConfig,
    producer::{FutureProducer, FutureRecord},
};
use serde_json::{Value, json};
use subtle::ConstantTimeEq;
use thiserror::Error;
use uuid::Uuid;

use super::{
    ActiveInput, digest_token,
    execution::RuleExecution,
    kafka_record::{KafkaRecord, NormalizedRecord, Outcome, ParsingContext, normalize_record},
    retention::{RawDelivery, RawRetention, SourcePosition, SourceRecord},
};

use crate::{
    ParseError, ParseLimits,
    events::{Catalog, EventError},
    observation::{Observation, ObservationEvent},
    repository::{KafkaSnapshot, Repository},
};

/// 接收报文时可返回 HTTP 或决定是否确认 Kafka 位点的错误。
#[derive(Clone, Copy, Debug, Error)]
pub enum ReceiveError {
    /// 运行资源不足或接入不可用。
    #[error("Ingest receive path is unavailable")]
    Busy,
    /// 指定接入不存在或未启用。
    #[error("Unknown or disabled input")]
    NotFound,
    /// 设备凭据无效。
    #[error("Invalid device token")]
    Unauthorized,
    /// 无法读取或装配当前规则。
    #[error("Input rules could not be loaded")]
    Rules,
    /// Event 或失败诊断未收到发布确认。
    #[error("Could not deliver an Ingest record")]
    Publish,
}

/// 共享的解析执行池、编译缓存和 Kafka 发布入口。
#[derive(Clone)]
pub struct Receiver {
    producer: FutureProducer,
    event_topic: Arc<str>,
    failure_topic: Arc<str>,
    source_record_topic: Option<Arc<str>>,
    catalog: Arc<Catalog>,
    execution: RuleExecution,
    observation: Observation,
}

/// 在线解析的 worker 数及待处理原始报文字节预算。
pub struct ExecutionCapacity {
    /// 当前进程可并行执行的规则数量。
    pub workers: usize,
    /// 原始报文总预算，单位字节。
    pub bytes: std::num::NonZeroUsize,
}

impl Receiver {
    /// 以原生 Kafka 客户端和业务预算装配报文处理器。
    pub fn new(
        client: &ClientConfig,
        event_topic: &str,
        failure_topic: &str,
        catalog: Catalog,
        limits: ParseLimits,
        capacity: ExecutionCapacity,
        observation: Observation,
    ) -> Result<Self, ReceiveError> {
        let producer = client
            .clone()
            .set("enable.idempotence", "true")
            .set("acks", "all")
            .set("message.timeout.ms", "6000")
            .set("queue.buffering.max.kbytes", "65536")
            .set("allow.auto.create.topics", "false")
            .create()
            .map_err(|_| ReceiveError::Publish)?;
        Ok(Self {
            producer,
            event_topic: event_topic.into(),
            failure_topic: failure_topic.into(),
            source_record_topic: None,
            catalog: Arc::new(catalog),
            execution: RuleExecution::new(limits, capacity),
            observation,
        })
    }

    /// 装配独立的原始日志主题。已开启留存的接入需要此主题。
    pub fn with_source_records(mut self, topic: &str) -> Self {
        self.source_record_topic = Some(topic.into());
        self
    }

    pub(crate) async fn http_target(
        &self,
        repository: &Repository,
        id: Uuid,
        bearer: &str,
    ) -> Result<ActiveInput, ReceiveError> {
        let input = repository
            .active_http_input(id)
            .await
            .map_err(|_| ReceiveError::Rules)?
            .ok_or(ReceiveError::NotFound)?;
        let expected = input.configuration["token_sha256"]
            .as_str()
            .unwrap_or_default();
        if !bool::from(digest_token(bearer).as_bytes().ct_eq(expected.as_bytes())) {
            return Err(ReceiveError::Unauthorized);
        }
        Ok(input)
    }

    pub(crate) async fn receive(
        &self,
        input: &ActiveInput,
        message: Vec<u8>,
    ) -> Result<bool, ReceiveError> {
        self.observation
            .record(input.id, ObservationEvent::Received);
        let bytes = self.execution.reserve_message(message.len())?;
        let key = (input.rule_id, input.rule_version);
        let program = self
            .execution
            .program(key, &input.definition, &self.catalog)
            .await?;
        let catalog = self.catalog.clone();
        let input_id = input.id;
        let input_name = input.name.clone();
        let vendor = input.vendor_name.clone();
        let product = input.product_name.clone();
        let rule_name = input.rule_name.clone();
        let input_revision = input.revision;
        let now = Utc::now().timestamp_millis();
        let id = Uuid::new_v4();
        let retention = self
            .retain_raw(
                input.id,
                id,
                now,
                &input.configuration["raw_retention"],
                &message,
            )
            .await?;
        let result = self
            .execution
            .parse(bytes, move || {
                normalize_record(
                    id,
                    &message,
                    now,
                    ParsingContext {
                        input_id,
                        input_name: &input_name,
                        input_revision,
                        vendor: &vendor,
                        product: &product,
                        rule_id: key.0,
                        rule_version: key.1,
                        rule_name: &rule_name,
                    },
                    &program,
                    &catalog,
                )
            })
            .await?;
        let skipped = result.skipped;
        self.deliver_result(input_id, result, None, now, retention)
            .await?;
        Ok(skipped)
    }

    async fn publish_event(
        &self,
        input: Uuid,
        fallback_key: &str,
        event: &Value,
    ) -> Result<(), ReceiveError> {
        let key = event["src_endpoint"]["ip"]
            .as_str()
            .or_else(|| event["device"]["hostname"].as_str())
            .or_else(|| event["user"]["name"].as_str())
            .unwrap_or(fallback_key);
        self.send(&self.event_topic, key, event).await?;
        self.observation
            .record(input, ObservationEvent::OutputConfirmed);
        Ok(())
    }

    pub(crate) async fn send(
        &self,
        topic: &str,
        key: &str,
        document: &Value,
    ) -> Result<(), ReceiveError> {
        let payload = document.to_string();
        self.producer
            .send(
                FutureRecord::to(topic).key(key).payload(payload.as_str()),
                Duration::from_secs(1),
            )
            .await
            .map_err(|_| ReceiveError::Publish)?;
        Ok(())
    }

    pub(crate) async fn receive_kafka(
        &self,
        record: KafkaRecord<'_>,
        input_id: Uuid,
        snapshot: KafkaSnapshot,
    ) -> Result<(), ReceiveError> {
        self.observation
            .record(input_id, ObservationEvent::Received);
        let position = Some((record.partition, record.offset));
        let received_at = record.received_at_ms;
        let source_id = record.source_id(input_id);
        if record.message.len() > self.execution.max_input_bytes() {
            // 这条消息永远无法取得预算。确认无正文诊断后推进位点，不截断或跳过报文静默确认。
            let retention = if snapshot.raw_retention["enabled"] == true {
                RawDelivery::SizeExceeded
            } else {
                RawDelivery::Disabled
            };
            return self
                .deliver_result(
                    input_id,
                    NormalizedRecord::invalid(source_id, ParseError::MessageTooLarge),
                    position,
                    received_at,
                    retention,
                )
                .await;
        }
        let bytes = self.execution.reserve_message(record.message.len())?;
        let key = (snapshot.parsing_rule_id, snapshot.parsing_rule_version);
        let program = self
            .execution
            .program(key, &snapshot.definition, &self.catalog)
            .await?;
        let retention = self
            .retain_raw(
                input_id,
                source_id,
                record.received_at_ms,
                &snapshot.raw_retention,
                record.message,
            )
            .await?;
        let message = record.message.to_owned();
        let (topic_id, partition, offset, received_at_ms) = (
            record.topic_id,
            record.partition,
            record.offset,
            record.received_at_ms,
        );
        let catalog = self.catalog.clone();
        let result = self
            .execution
            .parse(bytes, move || {
                let record = KafkaRecord {
                    topic_id,
                    partition,
                    offset,
                    received_at_ms,
                    message: &message,
                };
                record.normalize(
                    ParsingContext {
                        input_id,
                        input_name: &snapshot.source_name,
                        input_revision: snapshot.source_revision,
                        vendor: &snapshot.vendor_name,
                        product: &snapshot.product_name,
                        rule_name: &snapshot.parsing_rule_name,
                        rule_id: snapshot.parsing_rule_id,
                        rule_version: snapshot.parsing_rule_version,
                    },
                    &program,
                    &catalog,
                )
            })
            .await?;
        self.deliver_result(input_id, result, position, received_at, retention)
            .await
    }

    async fn deliver_result(
        &self,
        input_id: Uuid,
        result: NormalizedRecord,
        kafka_position: Option<(i32, i64)>,
        received_at: i64,
        retention: RawDelivery,
    ) -> Result<(), ReceiveError> {
        let mut valid = 0;
        let mut unknown = 0;
        for output in &result.outputs {
            match output.outcome {
                Outcome::Event(_) => valid += 1,
                Outcome::InvalidCandidate(EventError::UnknownClass) => unknown += 1,
                _ => {}
            }
        }
        if result.skipped {
            self.observation.record(input_id, ObservationEvent::Skipped);
        } else {
            self.observation.record(
                input_id,
                ObservationEvent::parsing_result(valid, result.outputs.len() - valid, unknown),
            );
        }
        let receipt = retention.receipt();
        for output in result.outputs {
            let id = output.id.to_string();
            let diagnostic = match output.outcome {
                Outcome::Event(mut event) => {
                    event["metadata"]["spx"]["raw_data_status"] = json!(retention.status());
                    if let Some((expires_at, position)) = receipt {
                        event["metadata"]["spx"]["raw_data_expires_at"] = json!(expires_at);
                        event["metadata"]["spx"]["raw_data_partition"] = json!(position.partition);
                        event["metadata"]["spx"]["raw_data_offset"] = json!(position.offset);
                    }
                    self.publish_event(input_id, &id, &event).await?;
                    continue;
                }
                Outcome::InvalidCandidate(issue) => json!({
                    "input_id":input_id, "source_record_id":result.source_record_id,
                    "index":output.index, "stage":"normalize", "issue":issue
                }),
                Outcome::InvalidRecord(code) => json!({
                    "input_id":input_id, "source_record_id":result.source_record_id,
                    "stage":"parse", "code":code
                }),
            };
            let mut diagnostic = diagnostic;
            diagnostic["received_at"] = json!(received_at);
            diagnostic["raw_data_status"] = json!(retention.status());
            if let Some((expires_at, position)) = receipt {
                diagnostic["raw_data_expires_at"] = json!(expires_at);
                diagnostic["raw_data_position"] = json!(position);
            }
            if let Some((partition, offset)) = kafka_position {
                diagnostic["partition"] = json!(partition);
                diagnostic["offset"] = json!(offset);
            }
            self.send(&self.failure_topic, &id, &diagnostic).await?;
            self.observation
                .record_diagnostic(input_id, output.id, &diagnostic);
        }
        self.observation
            .record(input_id, ObservationEvent::Confirmed);
        Ok(())
    }

    async fn retain_raw(
        &self,
        input: Uuid,
        id: Uuid,
        received_at: i64,
        policy: &Value,
        bytes: &[u8],
    ) -> Result<RawDelivery, ReceiveError> {
        if policy.is_null() {
            return Ok(RawDelivery::Disabled);
        }
        let policy: RawRetention =
            serde_json::from_value(policy.clone()).map_err(|_| ReceiveError::Rules)?;
        if !policy.enabled {
            return Ok(RawDelivery::Disabled);
        }
        if !policy.valid() {
            return Err(ReceiveError::Rules);
        }
        if bytes.len() > policy.max_bytes {
            return Ok(RawDelivery::SizeExceeded);
        }
        let topic = self
            .source_record_topic
            .as_deref()
            .ok_or(ReceiveError::Rules)?;
        let record = SourceRecord::new(policy, input, id, received_at, bytes);
        let expires_at = record.expires_at;
        let key = id.to_string();
        let payload = serde_json::to_vec(&record).map_err(|_| ReceiveError::Rules)?;
        let delivery = self
            .producer
            .send(
                FutureRecord::to(topic).key(&key).payload(&payload),
                Duration::from_secs(1),
            )
            .await
            .map_err(|_| ReceiveError::Publish)?;
        Ok(RawDelivery::Queued {
            expires_at,
            position: SourcePosition {
                partition: delivery.partition,
                offset: delivery.offset,
            },
        })
    }

    pub(crate) fn syslog_discarded(&self, input: Uuid, reason: &'static str) {
        self.observation.record(input, ObservationEvent::Discarded);
        self.observation.receive_rejection(reason);
    }

    pub(crate) async fn rejected_wire(
        &self,
        input: Uuid,
        code: &'static str,
    ) -> Result<(), ReceiveError> {
        self.send(
            &self.failure_topic,
            &input.to_string(),
            &json!({"input_id":input,"stage":"receive","code":code}),
        )
        .await
    }
}
