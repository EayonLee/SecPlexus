//! 生成协议专有配置，限制写入数据库的设备凭据和 Kafka 参数。
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use uuid::Uuid;

use super::{InputCreate, Protocol};
use crate::repository::RepositoryError;

// 生产数据源只保存令牌摘要，明文仅用于一次性返回和设备认证。
pub(crate) fn digest_token(token: &str) -> String {
    format!("{:x}", Sha256::digest(token.as_bytes()))
}

pub(crate) fn issue_token() -> String {
    format!("{}.{}", Uuid::new_v4().simple(), Uuid::new_v4().simple())
}

pub(crate) fn configuration(
    input: &InputCreate,
) -> Result<(Value, Option<String>), RepositoryError> {
    match input.protocol {
        Protocol::Http => {
            let token = issue_token();
            Ok((json!({"token_sha256":digest_token(&token)}), Some(token)))
        }
        Protocol::Syslog => {
            let port = input
                .syslog_port
                .filter(|port| *port > 0)
                .ok_or(RepositoryError::InvalidInput)?;
            Ok((json!({"port":port}), None))
        }
        Protocol::Kafka => {
            let valid_topic = |topic: &&str| {
                (1..=249).contains(&topic.len())
                    && ![".", ".."].contains(topic)
                    && topic
                        .bytes()
                        .all(|byte| byte.is_ascii_alphanumeric() || b"-_.".contains(&byte))
            };
            let topic = input
                .kafka_topic
                .as_deref()
                .filter(valid_topic)
                .ok_or(RepositoryError::InvalidInput)?;
            if input.kafka_brokers.is_empty()
                || input.kafka_brokers.len() > 16
                || input
                    .kafka_brokers
                    .iter()
                    .any(|host| !spx_connections::kafka::valid_broker(host))
                || input.kafka_credential.len() > 64
                || !input.kafka_credential.bytes().all(|byte| {
                    byte.is_ascii_lowercase() || byte.is_ascii_digit() || b"-_".contains(&byte)
                })
            {
                return Err(RepositoryError::InvalidInput);
            }
            let start = input
                .kafka_start_position
                .as_deref()
                .unwrap_or("since_created");
            if !matches!(start, "earliest" | "since_created") {
                return Err(RepositoryError::InvalidInput);
            }
            let mut config =
                json!({"brokers":input.kafka_brokers,"topic":topic,"start_position":start});
            if !input.kafka_credential.is_empty() {
                config["credential"] = json!(input.kafka_credential);
            }
            Ok((config, None))
        }
    }
}
