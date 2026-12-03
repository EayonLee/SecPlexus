//! Kafka 分区的不可变执行快照与准备水位。

use chrono::{DateTime, Utc};
use sqlx::{FromRow, types::Json};

use crate::parsing_rules::RuleDefinition;
use uuid::Uuid;

use crate::inputs::ActiveInput;

use super::{Repository, RepositoryError};

#[derive(FromRow)]
pub(crate) struct KafkaSnapshot {
    pub source_revision: i64,
    pub source_name: String,
    pub vendor_name: String,
    pub product_name: String,
    pub parsing_rule_id: Uuid,
    pub parsing_rule_version: i64,
    pub parsing_rule_name: String,
    pub definition: Json<RuleDefinition>,
    pub execution_contract: String,
    pub raw_retention: serde_json::Value,
}

pub(crate) struct PreparedKafka {
    /// 位点首次准备时锁定的执行配置。
    pub snapshot: KafkaSnapshot,
    /// 位点首次准备时的接收时间，UTC Unix 毫秒。
    pub received_at_ms: i64,
}

impl Repository {
    /// 冻结首次接收时间和执行快照。旧于水位的记录交给消费者向 Kafka 核对提交结果。
    pub(crate) async fn prepare_kafka(
        &self,
        input: &ActiveInput,
        topic: Uuid,
        partition: i32,
        offset: i64,
        received_at: DateTime<Utc>,
    ) -> Result<Option<PreparedKafka>, RepositoryError> {
        if offset < 0 || partition < 0 || topic.is_nil() {
            return Err(RepositoryError::InvalidInput);
        }
        let mut tx = self.pool.begin().await?;
        sqlx::query_file!(
            "sql/queries/kafka/ensure_head.sql",
            input.id,
            partition,
            topic,
            offset,
            received_at
        )
        .execute(&mut *tx)
        .await?;
        // 持有单个分区水位锁，直到同一位点的快照及推进在事务内完成。
        let head = sqlx::query_file!("sql/queries/kafka/lock_head.sql", input.id, partition)
            .fetch_one(&mut *tx)
            .await?;
        if head.topic_id != topic {
            return Err(RepositoryError::Conflict);
        }
        let prepared = head.prepared_through;
        if offset < prepared {
            tx.rollback().await?;
            return Ok(None);
        }
        let existing = sqlx::query_file_as!(
            KafkaSnapshot,
            "sql/queries/kafka/kafka_snapshot_at_offset.sql",
            input.id,
            partition,
            offset,
        )
        .fetch_optional(&mut *tx)
        .await?;
        let snapshot = match existing {
            Some(snapshot)
                if offset <= prepared
                    || (snapshot.source_revision == input.revision
                        && snapshot.parsing_rule_id == input.rule_id
                        && snapshot.parsing_rule_version == input.rule_version) =>
            {
                snapshot
            }
            _ => {
                let actual = sqlx::query_file!("sql/queries/kafka/lock_active_rule.sql", input.id)
                    .fetch_optional(&mut *tx)
                    .await?
                    .map(|row| (row.revision, row.id, row.version));
                if actual != Some((input.revision, input.rule_id, input.rule_version)) {
                    return Err(RepositoryError::Conflict);
                }
                sqlx::query_file_as!(
                    KafkaSnapshot,
                    "sql/queries/kafka/insert_snapshot.sql",
                    input.id,
                    partition,
                    offset,
                    input.revision,
                    &input.name,
                    &input.vendor_name,
                    &input.product_name,
                    input.rule_id,
                    input.rule_version,
                    &input.rule_name,
                    serde_json::to_value(&input.definition)
                        .expect("rule definition is serializable"),
                    &input.configuration["raw_retention"],
                )
                .fetch_one(&mut *tx)
                .await?
            }
        };
        if snapshot.execution_contract != "rule-v1" {
            return Err(RepositoryError::Conflict);
        }
        let received_at = if offset > prepared {
            sqlx::query_file!(
                "sql/queries/kafka/advance_head.sql",
                input.id,
                partition,
                offset,
                received_at
            )
            .execute(&mut *tx)
            .await?;
            received_at
        } else {
            head.prepared_received_at
        };
        tx.commit().await?;
        Ok(Some(PreparedKafka {
            snapshot,
            received_at_ms: received_at.timestamp_millis(),
        }))
    }
}
