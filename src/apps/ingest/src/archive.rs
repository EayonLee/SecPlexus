//! 平台事件及来源原文的 Kafka 批读、ClickHouse 落库及位点确认。

use std::sync::Arc;
use std::time::Duration;

use rdkafka::{
    ClientConfig, Message, Offset, TopicPartitionList,
    consumer::{CommitMode, Consumer, StreamConsumer},
    error::KafkaError,
    message::OwnedMessage,
    producer::{FutureProducer, FutureRecord},
};
use serde_json::json;
use thiserror::Error;
use tokio::time::{Instant, timeout_at};

use crate::events::Catalog;
use crate::inputs::retention::SourceRecord;
use crate::kafka::Assignment;
use crate::repository::event_store::{EventStore, StoreError};

// 单条事件的解码限制独立于归档合批的字节目标。
const MAX_EVENT_WIRE_BYTES: usize = 4 * 1024 * 1024;

/// 单次归档读取的条数、字节数和等候预算。
#[derive(Clone, Copy)]
pub struct ArchiveLimits {
    /// 批次内最多记录数。
    pub batch_records: usize,
    /// 批次内报文体目标累计字节数。
    pub batch_bytes: usize,
    /// 等待其余记录填充批次的时限。
    pub batch_wait: Duration,
}

impl Default for ArchiveLimits {
    fn default() -> Self {
        Self {
            batch_records: 1_000,
            batch_bytes: 4 * 1024 * 1024,
            batch_wait: Duration::from_millis(250),
        }
    }
}

/// 采集、校验、写入或提交 Kafka 位点时的错误。
#[derive(Debug, Error)]
pub enum ArchiveError {
    /// 无法用当前设置启动归档。
    #[error("Invalid archive settings")]
    Configuration,
    /// Kafka 操作失败，保留可安全公开的机器错误码。
    #[error("Kafka operation failed: {0:?}")]
    Kafka(Option<rdkafka::error::RDKafkaErrorCode>),
    /// 分区分配未完成或失效。
    #[error("Kafka partition assignment failed")]
    Assignment,
    /// broker 返回的位点无法安全使用。
    #[error("Kafka returned an invalid offset")]
    InvalidOffset,
    /// ClickHouse 写入或查询失败。
    #[error(transparent)]
    Store(#[from] StoreError),
    /// 阻塞式驱动操作所在的任务失败。
    #[error("Could not join archive worker")]
    Worker(#[from] tokio::task::JoinError),
}

impl From<KafkaError> for ArchiveError {
    fn from(error: KafkaError) -> Self {
        Self::Kafka(error.rdkafka_error_code())
    }
}

/// 独立归档进程的有界读取、写入和确认状态。
pub struct Archive {
    consumer: Arc<StreamConsumer<Assignment>>,
    producer: FutureProducer,
    topic: String,
    failures_topic: String,
    store: EventStore,
    catalog: Arc<Catalog>,
    limits: ArchiveLimits,
    pending: Option<(u64, OwnedMessage)>,
}

impl Archive {
    /// 装配归档消费者、诊断生产者和 Event 存储。
    pub fn connect(
        kafka: &ClientConfig,
        topic: &str,
        failures_topic: &str,
        consumer_group: &str,
        store: EventStore,
        catalog: impl Into<Arc<Catalog>>,
        limits: ArchiveLimits,
    ) -> Result<Self, ArchiveError> {
        let valid_topic = |name: &str| {
            (1..=249).contains(&name.len())
                && name != "."
                && name != ".."
                && name
                    .bytes()
                    .all(|byte| byte.is_ascii_alphanumeric() || b"._-".contains(&byte))
        };
        if !valid_topic(topic)
            || !valid_topic(failures_topic)
            || topic == failures_topic
            || consumer_group.is_empty()
            || limits.batch_records == 0
            || limits.batch_bytes == 0
            || limits.batch_wait.is_zero()
        {
            return Err(ArchiveError::Configuration);
        }
        let consumer: StreamConsumer<Assignment> = kafka
            .clone()
            .set("group.id", consumer_group)
            .set("enable.auto.commit", "false")
            .set("enable.auto.offset.store", "false")
            .set("allow.auto.create.topics", "false")
            .set("auto.offset.reset", "error")
            .set("partition.assignment.strategy", "range")
            .set(
                "queued.max.messages.kbytes",
                limits.batch_bytes.div_ceil(1024).to_string(),
            )
            .create_with_context(Assignment::default())?;
        consumer.subscribe(&[topic])?;
        let producer = kafka
            .clone()
            .set("enable.idempotence", "true")
            .set("acks", "all")
            .set("message.timeout.ms", "10000")
            .set("allow.auto.create.topics", "false")
            .create()?;
        Ok(Self {
            consumer: Arc::new(consumer),
            producer,
            topic: topic.into(),
            failures_topic: failures_topic.into(),
            store,
            catalog: catalog.into(),
            limits,
            pending: None,
        })
    }

    /// 消费组已经处理过分配，且没有检测到分配失败或丢失。
    pub fn joined_group(&self) -> bool {
        self.consumer.context().epoch() > 0
            && !self.consumer.context().failed()
            && !self.consumer.assignment_lost()
    }

    /// 读取当前分配分区在 broker 上已确认的位点。
    pub async fn committed_offsets(&self) -> Result<TopicPartitionList, ArchiveError> {
        let consumer = self.consumer.clone();
        Ok(
            tokio::task::spawn_blocking(move || consumer.committed(Duration::from_secs(5)))
                .await??,
        )
    }

    async fn take_batch(&mut self) -> Result<(u64, Vec<OwnedMessage>), ArchiveError> {
        let context = self.consumer.context();
        let deadline = Instant::now() + self.limits.batch_wait;
        let mut epoch = context.epoch();
        let mut records = Vec::new();
        let mut bytes = 0_usize;
        if let Some((pending_epoch, record)) = self.pending.take()
            && epoch == pending_epoch
        {
            bytes = record.payload().map_or(0, <[u8]>::len);
            records.push(record);
        }
        while records.len() < self.limits.batch_records && bytes < self.limits.batch_bytes {
            if context.failed() {
                return Err(ArchiveError::Assignment);
            }
            let Ok(result) = timeout_at(deadline, self.consumer.recv()).await else {
                break;
            };
            let record = result?.detach();
            let current_epoch = context.epoch();
            if current_epoch != epoch {
                records.clear();
                bytes = 0;
                epoch = current_epoch;
            }
            let next_size = bytes.saturating_add(record.payload().map_or(0, <[u8]>::len));
            if next_size > self.limits.batch_bytes && !records.is_empty() {
                self.pending = Some((epoch, record));
                break;
            }
            bytes = next_size;
            records.push(record);
        }
        if context.failed() {
            return Err(ArchiveError::Assignment);
        }
        Ok((epoch, records))
    }

    async fn commit_batch(
        &self,
        epoch: u64,
        records: &[OwnedMessage],
    ) -> Result<usize, ArchiveError> {
        let mut offsets = TopicPartitionList::new();
        for record in records {
            let next = record
                .offset()
                .checked_add(1)
                .filter(|offset| *offset > 0)
                .ok_or(ArchiveError::InvalidOffset)?;
            if let Some(mut partition) = offsets.find_partition(&self.topic, record.partition()) {
                partition.set_offset(Offset::Offset(next))?;
            } else {
                offsets.add_partition_offset(
                    &self.topic,
                    record.partition(),
                    Offset::Offset(next),
                )?;
            }
        }
        let consumer = self.consumer.clone();
        let committed = tokio::task::spawn_blocking(move || {
            if consumer.context().epoch() != epoch || consumer.assignment_lost() {
                return Ok(false);
            }
            consumer.commit(&offsets, CommitMode::Sync)?;
            Ok::<bool, KafkaError>(true)
        })
        .await??;
        Ok(if committed { records.len() } else { 0 })
    }

    /// 在统一的字节和时间预算内归档一批原文。
    pub async fn run_source_batch(&mut self) -> Result<usize, ArchiveError> {
        let (epoch, records) = self.take_batch().await?;
        if records.is_empty() {
            return Ok(0);
        }
        let mut sources = Vec::with_capacity(records.len());
        let mut rejected = Vec::new();
        for record in &records {
            let source = record
                .payload()
                .filter(|data| data.len() <= SourceRecord::MAX_WIRE_BYTES)
                .and_then(|data| serde_json::from_slice::<SourceRecord>(data).ok());
            match source {
                Some(source) => match EventStore::project_source(&source) {
                    Ok(row) => sources.push(row),
                    Err(StoreError::InvalidEvent(_)) => rejected.push(record),
                    Err(error) => return Err(error.into()),
                },
                None => rejected.push(record),
            }
        }
        self.store.insert_sources(&sources).await?;
        for record in rejected {
            // 诊断只保存源 Kafka 位点及失败分类。broker 未确认时，保留源位点重试。
            self.publish_rejection(record, "invalid_source_record")
                .await?;
        }
        self.commit_batch(epoch, &records).await
    }

    /// 在统一的字节和时间预算内归档一批标准事件。
    pub async fn run_batch(&mut self) -> Result<usize, ArchiveError> {
        let (epoch, records) = self.take_batch().await?;
        if records.is_empty() {
            return Ok(0);
        }
        let mut rows = Vec::with_capacity(records.len());
        let mut diagnostics = Vec::new();
        for record in &records {
            let payload = record
                .payload()
                .and_then(|payload| std::str::from_utf8(payload).ok());
            let issue = match payload {
                Some(raw) if raw.len() > MAX_EVENT_WIRE_BYTES => Some("event_too_large"),
                Some(raw) => match self.store.project(&self.catalog, raw) {
                    Ok(row) => {
                        rows.push(row);
                        None
                    }
                    Err(StoreError::InvalidEvent(_)) => Some("invalid_event"),
                    Err(error) => return Err(error.into()),
                },
                None => Some("invalid_event_encoding"),
            };
            if let Some(code) = issue {
                diagnostics.push((record, code));
            }
        }
        self.store.insert(&rows).await?;
        for (record, code) in diagnostics {
            self.publish_rejection(record, code).await?;
        }
        self.commit_batch(epoch, &records).await
    }

    async fn publish_rejection(
        &self,
        record: &OwnedMessage,
        code: &str,
    ) -> Result<(), ArchiveError> {
        let key = format!("{}/{}/{}", self.topic, record.partition(), record.offset());
        let payload = json!({
            "topic": self.topic,
            "partition": record.partition(),
            "offset": record.offset(),
            "code": code,
            "stage": "archive",
        })
        .to_string();
        self.producer
            .send(
                FutureRecord::to(&self.failures_topic)
                    .key(&key)
                    .payload(&payload),
                Duration::from_secs(2),
            )
            .await
            .map_err(|(error, _)| error)?;
        Ok(())
    }
}
