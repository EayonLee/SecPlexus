//! 从外部 Kafka 消费并确认已发布的源位点。

use std::{collections::HashMap, sync::Arc, time::Duration};

use chrono::Utc;
use rdkafka::{
    Message, Offset, TopicPartitionList,
    consumer::{CommitMode, Consumer, StreamConsumer},
};
use tokio::{sync::watch, time::Instant};

use super::Failure;
use crate::{
    config::ExternalKafka,
    inputs::kafka_record::KafkaRecord,
    inputs::{ActiveInput, Receiver},
    kafka::Assignment,
    repository::Repository,
};

pub(super) async fn run(
    input: ActiveInput,
    receiver: Receiver,
    repo: Repository,
    credentials: Arc<ExternalKafka>,
    mut stop: watch::Receiver<bool>,
) -> Result<(), Failure> {
    let brokers: Vec<String> = serde_json::from_value(input.configuration["brokers"].clone())?;
    let topic = input.configuration["topic"]
        .as_str()
        .ok_or("Missing Kafka topic")?
        .to_owned();
    let credential = input.configuration["credential"]
        .as_str()
        .unwrap_or_default();
    let group = format!("secplexus-ingest-{}", input.id);
    let mut config = credentials.connect(&brokers, credential)?;
    let since = (input.configuration["start_position"] == "since_created")
        .then_some(input.created_at.timestamp_millis());
    config
        .set("group.id", group)
        .set("enable.auto.commit", "false")
        .set("enable.auto.offset.store", "false")
        .set("auto.offset.reset", "error")
        .set("allow.auto.create.topics", "false")
        .set("partition.assignment.strategy", "range")
        .set("queued.max.messages.kbytes", "4096")
        .set("socket.timeout.ms", "10000");
    let consumer: Arc<StreamConsumer<Assignment>> =
        Arc::new(config.create_with_context(Assignment::starting(since))?);
    consumer.subscribe(&[&topic])?;
    let mut identity = None;
    let mut checked_at = Instant::now();
    let mut epoch = u64::MAX;
    let mut paused = HashMap::<i32, (i64, Instant)>::new();
    while !*stop.borrow() {
        if consumer.context().failed() {
            return Err("Kafka partition assignment failed".into());
        }
        if consumer.context().epoch() != epoch {
            paused.clear();
        }
        let due: Vec<_> = paused
            .iter()
            .filter(|(_, (_, retry_at))| *retry_at <= Instant::now())
            .map(|(&partition, &(offset, _))| (partition, offset))
            .collect();
        for (partition, offset) in due {
            let detached = consumer.clone();
            let name = topic.clone();
            let resumed = tokio::task::spawn_blocking(move || {
                if detached.context().epoch() != epoch || detached.assignment_lost() {
                    return Ok(());
                }
                // Pausing can leave records in the local queue. Seek to the unconfirmed
                // offset before resuming, so none of those records can leapfrog it.
                detached.seek(
                    &name,
                    partition,
                    Offset::Offset(offset),
                    Duration::from_secs(1),
                )?;
                let mut target = TopicPartitionList::new();
                target.add_partition(&name, partition);
                detached.resume(&target)
            })
            .await?;
            if resumed.is_ok() {
                paused.remove(&partition);
            } else {
                paused.insert(partition, (offset, Instant::now() + Duration::from_secs(5)));
            }
        }
        let record = tokio::select! {
            _ = stop.changed() => return Ok(()),
            record = tokio::time::timeout(Duration::from_secs(2),consumer.recv()) => match record {
                Ok(record) => record?,
                Err(_) => continue,
            }
        };
        let received_at = Utc::now();
        let generation = consumer.context().epoch();
        if identity.is_none()
            || generation != epoch
            || checked_at.elapsed() >= Duration::from_secs(15)
        {
            let detached = consumer.clone();
            let name = topic.clone();
            let actual = tokio::task::spawn_blocking(move || {
                crate::kafka::topic_id::read(detached.client(), &name)
            })
            .await?
            .ok_or("Kafka topic identity is unavailable")?;
            if let Some(old) = identity
                && old != actual
            {
                return Err("Kafka topic identity changed".into());
            }
            identity = Some(actual);
            epoch = generation;
            checked_at = Instant::now();
        }
        let topic_id = identity.ok_or("Kafka topic identity is unavailable")?;
        let partition = record.partition();
        let offset = record.offset();
        if consumer.context().epoch() != generation
            || consumer.assignment_lost()
            || paused.contains_key(&partition)
        {
            continue;
        }
        let prepared = repo
            .prepare_kafka(&input, topic_id, partition, offset, received_at)
            .await?;
        if consumer.context().epoch() != generation || consumer.assignment_lost() {
            continue;
        }
        let Some(prepared) = prepared else {
            // 重平衡期间可能读到旧分配缓冲中的副本。只有 broker 的提交水位能证明它已确认。
            let mut partition_query = TopicPartitionList::new();
            partition_query.add_partition(&topic, partition);
            let name = topic.clone();
            let detached = consumer.clone();
            let covered = tokio::task::spawn_blocking(move || {
                let offsets =
                    detached.committed_offsets(partition_query, Duration::from_secs(5))?;
                if let Some(position) = offsets.find_partition(&name, partition) {
                    position.error()?;
                    return Ok(matches!(position.offset(), Offset::Offset(next) if next > offset));
                }
                Ok::<_, rdkafka::error::KafkaError>(false)
            })
            .await??;
            if covered || consumer.context().epoch() != generation || consumer.assignment_lost() {
                continue;
            }
            tracing::warn!(
                event = "ingest.kafka.offset_before_preparation",
                input_id = %input.id,
                partition,
                offset,
                "Kafka cannot confirm an earlier prepared offset"
            );
            return Err("Kafka offset was rewound before the prepared position".into());
        };
        let payload = record.payload();
        let delivery = if let Some(message) = payload {
            let record = KafkaRecord {
                topic_id,
                partition,
                offset,
                received_at_ms: prepared.received_at_ms,
                message,
            };
            receiver
                .receive_kafka(record, input.id, prepared.snapshot)
                .await
        } else {
            receiver.rejected_wire(input.id, "missing_payload").await
        };
        if let Err(error) = delivery {
            if consumer.context().epoch() != generation || consumer.assignment_lost() {
                continue;
            }
            let mut target = TopicPartitionList::new();
            target.add_partition(&topic, partition);
            consumer.pause(&target)?;
            paused.insert(partition, (offset, Instant::now() + Duration::from_secs(5)));
            tracing::warn!(
                event = "ingest.kafka.partition_paused",
                input_id = %input.id,
                partition,
                offset,
                %error,
                "Kafka partition waits for delivery retry"
            );
            continue;
        }
        let mut confirmed = TopicPartitionList::new();
        let next = offset.checked_add(1).ok_or("Kafka offset overflow")?;
        confirmed.add_partition_offset(&topic, partition, Offset::Offset(next))?;
        let detached = consumer.clone();
        tokio::task::spawn_blocking(move || {
            if detached.context().epoch() == generation && !detached.assignment_lost() {
                detached.commit(&confirmed, CommitMode::Sync)?;
            }
            Ok::<_, rdkafka::error::KafkaError>(())
        })
        .await??;
    }
    Ok(())
}

#[cfg(test)]
mod tests;
