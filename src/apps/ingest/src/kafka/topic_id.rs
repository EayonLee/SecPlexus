//! 从 Kafka 管理接口读取主题 UUID，用于区分同名主题的不同实例。

#![allow(unsafe_code)]

use std::{ffi::CString, ptr::null};

use rdkafka::{ClientContext, bindings::*, client::Client};
use uuid::Uuid;

/// The safe rdkafka wrapper does not expose DescribeTopics. The native response owns
/// its topic description and UUID until event_destroy, so only copy the UUID out.
pub fn read(client: &Client<impl ClientContext>, topic: &str) -> Option<Uuid> {
    let topic = CString::new(topic).ok()?;
    let mut name = topic.as_ptr();
    let client = client.native_ptr();
    // SAFETY: client is borrowed for this synchronous call. Native requests clone the
    // collection before returning. Every owned queue, collection and event is destroyed once.
    unsafe {
        let queue = rd_kafka_queue_new(client);
        if queue.is_null() {
            return None;
        }
        let collection = rd_kafka_TopicCollection_of_topic_names(&mut name, 1);
        if collection.is_null() {
            rd_kafka_queue_destroy(queue);
            return None;
        }
        rd_kafka_DescribeTopics(client, collection, null(), queue);
        rd_kafka_TopicCollection_destroy(collection);
        let event = rd_kafka_queue_poll(queue, 5_000);
        rd_kafka_queue_destroy(queue);
        if event.is_null() {
            return None;
        }

        let result = rd_kafka_event_DescribeTopics_result(event);
        let uuid = if result.is_null() {
            None
        } else {
            let mut count = 0;
            let entries = rd_kafka_DescribeTopics_result_topics(result, &mut count);
            if count != 1 || entries.is_null() || (*entries).is_null() {
                None
            } else {
                let raw = rd_kafka_TopicDescription_topic_id(*entries);
                if raw.is_null() {
                    None
                } else {
                    let most = rd_kafka_Uuid_most_significant_bits(raw).cast_unsigned();
                    let least = rd_kafka_Uuid_least_significant_bits(raw).cast_unsigned();
                    let uuid = Uuid::from_u64_pair(most, least);
                    (!uuid.is_nil()).then_some(uuid)
                }
            }
        };
        rd_kafka_event_destroy(event);
        uuid
    }
}
