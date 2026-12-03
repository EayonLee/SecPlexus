//! 按原文的传输位点查询留存与归档进度。

use std::{sync::Arc, time::Duration};

use rdkafka::{
    ClientConfig, Offset, TopicPartitionList,
    consumer::{BaseConsumer, Consumer},
    error::KafkaError,
};

use crate::inputs::retention::SourcePosition;

/// 使用原文归档组的已确认位置判断缺行是否还能恢复。
#[derive(Clone)]
pub struct SourceArchive {
    consumer: Arc<BaseConsumer>,
    topic: Arc<str>,
}

impl SourceArchive {
    /// 装配只查询位点的客户端，无需加入或订阅归档组。
    pub fn new(
        kafka: &ClientConfig,
        topic: &str,
        consumer_group: &str,
    ) -> Result<Self, KafkaError> {
        let consumer = kafka
            .clone()
            .set("group.id", consumer_group)
            .set("allow.auto.create.topics", "false")
            .create()?;
        Ok(Self {
            consumer: Arc::new(consumer),
            topic: topic.into(),
        })
    }

    /// 已完成归档确认或报文已移出传输窗口时返回 true。
    pub(crate) async fn passed(&self, position: SourcePosition) -> Result<bool, KafkaError> {
        let consumer = self.consumer.clone();
        let topic = self.topic.clone();
        tokio::task::spawn_blocking(move || {
            let timeout = Duration::from_secs(2);
            let mut partitions = TopicPartitionList::new();
            partitions.add_partition(&topic, position.partition);
            let commits = consumer.committed_offsets(partitions, timeout)?;
            if let Some(entry) = commits.find_partition(&topic, position.partition) {
                entry.error()?;
                if matches!(entry.offset(), Offset::Offset(next) if next > position.offset) {
                    return Ok(true);
                }
            }
            let (oldest, _) = consumer.fetch_watermarks(&topic, position.partition, timeout)?;
            Ok(oldest > position.offset)
        })
        .await
        .map_err(|_| KafkaError::Canceled)?
    }
}
