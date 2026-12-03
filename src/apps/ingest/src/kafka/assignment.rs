//! Ingest 两类 Kafka 消费者共用的分区分配和重平衡状态。
use std::{
    sync::atomic::{AtomicBool, AtomicU64, Ordering},
    time::Duration,
};

use rdkafka::{
    ClientContext, Offset, TopicPartitionList,
    bindings::rd_kafka_resp_err_t,
    consumer::{BaseConsumer, Consumer, ConsumerContext},
    error::KafkaError,
};

/// 两种消费者共用的分区生命周期及初始位点策略。
#[derive(Default)]
pub(crate) struct Assignment {
    /// 每次重新分配或撤销分区时递增，供工作线程判断分配是否已变。
    epoch: AtomicU64,
    /// 分区分配失败时置位，消费循环需要报告失败并退出。
    failed: AtomicBool,
    /// 未提交分区的可选起点，使用 Unix 毫秒。
    since_ms: Option<i64>,
}

impl Assignment {
    /// 构造消费者的初始位点策略。已有提交的分区按已提交位点继续。
    pub(crate) fn starting(since_ms: Option<i64>) -> Self {
        Self {
            since_ms,
            ..Self::default()
        }
    }

    /// 读取当前分区分配代次。
    pub(crate) fn epoch(&self) -> u64 {
        self.epoch.load(Ordering::Acquire)
    }

    /// 查询消费循环是否需要因分配错误结束。
    pub(crate) fn failed(&self) -> bool {
        self.failed.load(Ordering::Acquire)
    }
}

impl ClientContext for Assignment {}

impl ConsumerContext for Assignment {
    fn rebalance(
        &self,
        consumer: &BaseConsumer<Self>,
        error: rd_kafka_resp_err_t,
        partitions: &mut TopicPartitionList,
    ) {
        // 先发布代次变化，使外部工作循环能够识别已失效的分区分配。
        self.epoch.fetch_add(1, Ordering::AcqRel);
        let result = match error {
            rd_kafka_resp_err_t::RD_KAFKA_RESP_ERR__ASSIGN_PARTITIONS => (|| {
                let committed =
                    consumer.committed_offsets(partitions.clone(), Duration::from_secs(5))?;
                let mut unassigned = TopicPartitionList::new();
                for mut partition in partitions.elements() {
                    let position =
                        match committed.find_partition(partition.topic(), partition.partition()) {
                            Some(entry) => {
                                entry.error()?;
                                entry.offset()
                            }
                            None => Offset::Invalid,
                        };
                    // 仅对尚未提交过的分区使用启动时间或最早位点。
                    match position {
                        Offset::Invalid => {
                            if let Some(since) = self.since_ms {
                                unassigned.add_partition_offset(
                                    partition.topic(),
                                    partition.partition(),
                                    Offset::Offset(since),
                                )?;
                            } else {
                                partition.set_offset(Offset::Beginning)?;
                            }
                        }
                        Offset::Offset(_) => partition.set_offset(position)?,
                        _ => return Err(KafkaError::SetPartitionOffset(error.into())),
                    }
                }
                if unassigned.count() > 0 {
                    let positions =
                        consumer.offsets_for_times(unassigned, Duration::from_secs(5))?;
                    for position in positions.elements() {
                        position.error()?;
                        let offset = match position.offset() {
                            Offset::Offset(_) => position.offset(),
                            Offset::Invalid | Offset::End => Offset::End,
                            _ => return Err(KafkaError::SetPartitionOffset(error.into())),
                        };
                        partitions.set_partition_offset(
                            position.topic(),
                            position.partition(),
                            offset,
                        )?;
                    }
                }
                consumer.assign(partitions)
            })(),
            rd_kafka_resp_err_t::RD_KAFKA_RESP_ERR__REVOKE_PARTITIONS => consumer.unassign(),
            _ => Err(KafkaError::Rebalance(error.into())),
        };
        if result.is_err() {
            let _ = consumer.unassign();
            self.failed.store(true, Ordering::Release);
        }
    }
}
