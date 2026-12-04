//! 平台事件主题的初始化与运维预检。

use std::{error::Error, time::Duration};

use crate::{config::Config, inputs::retention::SourceRecord};
use rdkafka::admin::{
    AdminClient, AdminOptions, NewTopic, OwnedResourceSpecifier, ResourceSpecifier,
    TopicReplication,
};

/// 校验已有主题的保留期与归档消费权限。
pub async fn check(config: &Config, store: bool) -> Result<(), Box<dyn Error>> {
    let kafka = config.kafka.client()?;
    let topics = config.kafka.topics()?;
    let admin: AdminClient<_> = kafka.create()?;
    let requests = [
        ResourceSpecifier::Topic(&topics.events),
        ResourceSpecifier::Topic(&topics.failures),
        ResourceSpecifier::Topic(&topics.source_records),
    ];
    let options = AdminOptions::new().request_timeout(Some(Duration::from_secs(8)));
    let resources = admin.describe_configs(&requests, &options).await?;
    if resources.len() != requests.len() {
        return Err("Kafka did not return all Ingest topic settings".into());
    }
    for resource in resources {
        let resource = resource
            .map_err(|error| format!("Cannot read Kafka topic configuration: {error:?}"))?;
        let OwnedResourceSpecifier::Topic(topic) = &resource.specifier else {
            return Err("Kafka returned a configuration for an unexpected resource".into());
        };
        let is_source = topic == &topics.source_records;
        let expected_retention = if is_source {
            topics.source_retention_ms
        } else {
            topics.retention_ms
        };
        let retention = resource
            .get("retention.ms")
            .and_then(|entry| entry.value.as_deref())
            .and_then(|value| value.parse::<u64>().ok());
        if retention != Some(expected_retention) {
            return Err("Kafka topic retention differs from configuration".into());
        }
        if is_source {
            let max_bytes = resource
                .get("max.message.bytes")
                .and_then(|entry| entry.value.as_deref())
                .and_then(|value| value.parse::<usize>().ok());
            if max_bytes.is_none_or(|limit| limit < SourceRecord::MAX_WIRE_BYTES + 1024) {
                return Err(
                    "Kafka source record topic cannot carry the largest retained record".into(),
                );
            }
        }
    }
    if store {
        use rdkafka::consumer::{BaseConsumer, Consumer};
        for (group, topic) in [
            (topics.store_group, topics.events),
            (topics.source_store_group, topics.source_records),
        ] {
            let reader: BaseConsumer = kafka
                .clone()
                .set("group.id", group)
                .set("allow.auto.create.topics", "false")
                .create()?;
            tokio::task::spawn_blocking(move || {
                let metadata = reader.fetch_metadata(Some(&topic), Duration::from_secs(5))?;
                let mut partitions = rdkafka::TopicPartitionList::new();
                for partition in metadata
                    .topics()
                    .iter()
                    .flat_map(|value| value.partitions())
                {
                    partitions.add_partition(&topic, partition.id());
                }
                if partitions.count() == 0 {
                    return Err(rdkafka::error::KafkaError::NoMessageReceived);
                }
                let committed = reader.committed_offsets(partitions, Duration::from_secs(5))?;
                for entry in committed.elements() {
                    entry.error()?;
                }
                Ok(())
            })
            .await??;
        }
    }
    Ok(())
}

/// 创建缺失的事件和诊断主题。
pub async fn init(config: &Config) -> Result<(), Box<dyn Error>> {
    let broker = config.kafka.client()?;
    let topics = config.kafka.topics()?;
    let admin: AdminClient<_> = broker.create()?;
    let retention = topics.retention_ms.to_string();
    let events = NewTopic::new(&topics.events, 1, TopicReplication::Fixed(1))
        .set("retention.ms", &retention);
    let failures = NewTopic::new(&topics.failures, 1, TopicReplication::Fixed(1))
        .set("retention.ms", &retention);
    let source_retention = topics.source_retention_ms.to_string();
    let originals = NewTopic::new(&topics.source_records, 1, TopicReplication::Fixed(1))
        .set("retention.ms", &source_retention)
        .set("max.message.bytes", "1048576");
    let options = AdminOptions::new().request_timeout(Some(Duration::from_secs(10)));
    let results = admin
        .create_topics([&events, &failures, &originals], &options)
        .await?;
    for (_, error) in results.into_iter().filter_map(Result::err) {
        if error != rdkafka::error::RDKafkaErrorCode::TopicAlreadyExists {
            return Err(format!("Could not create Kafka Event topics: {error:?}").into());
        }
    }
    Ok(())
}
