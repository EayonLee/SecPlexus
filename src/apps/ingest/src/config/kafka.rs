//! 平台事件 Kafka 的连接与命名空间，外部数据源配置由 inputs 持有。

use rdkafka::ClientConfig;
use serde::Deserialize;
use spx_connections::kafka::Security;

use super::ConfigError;

/// 平台 Kafka 传输配置及 Ingest 主题命名。
#[derive(Deserialize)]
pub struct Kafka {
    brokers: String,
    #[serde(flatten)]
    security: Security,
    namespace: String,
    retention_days: String,
}

impl Kafka {
    /// 装配平台 Kafka 连接。主题、消费者组和保留期由 Ingest 持有。
    pub fn client(&self) -> Result<ClientConfig, ConfigError> {
        Ok(self.security.client(&self.brokers)?)
    }

    /// 从命名空间和保留天数得到主题、消费组及毫秒保留期。
    pub fn topics(&self) -> Result<Topics, ConfigError> {
        let namespace = &self.namespace;
        if !(1..=100).contains(&namespace.len())
            || !namespace
                .bytes()
                .all(|byte| byte.is_ascii_alphanumeric() || b"-_.".contains(&byte))
        {
            return Err(ConfigError::Setting("kafka.namespace"));
        }
        let retention = self
            .retention_days
            .parse::<u32>()
            .ok()
            .filter(|days| (1..=3650).contains(days))
            .ok_or(ConfigError::Setting("kafka.retention_days"))?;
        use crate::kafka::resources::{
            ARCHIVE_GROUP_SUFFIX, EVENT_TOPIC_SUFFIX, FAILURE_TOPIC_SUFFIX,
            SOURCE_RECORD_GROUP_SUFFIX, SOURCE_RECORD_TOPIC_SUFFIX,
        };
        Ok(Topics {
            events: format!("{namespace}{EVENT_TOPIC_SUFFIX}"),
            failures: format!("{namespace}{FAILURE_TOPIC_SUFFIX}"),
            source_records: format!("{namespace}{SOURCE_RECORD_TOPIC_SUFFIX}"),
            source_store_group: format!("{namespace}{SOURCE_RECORD_GROUP_SUFFIX}"),
            store_group: format!("{namespace}{ARCHIVE_GROUP_SUFFIX}"),
            retention_ms: u64::from(retention) * 86_400_000,
            source_retention_ms: 86_400_000,
        })
    }
}

/// 平台 Event 交付与归档使用的资源名和保留周期。
pub struct Topics {
    /// 标准化 Event 主题。
    pub events: String,
    /// 解析和归档诊断主题。
    pub failures: String,
    /// 原始记录投递主题。
    pub source_records: String,
    /// 原始记录独立归档消费组。
    pub source_store_group: String,
    /// 归档进程消费组。
    pub store_group: String,
    /// 两个平台主题的保留时长，单位毫秒。
    pub retention_ms: u64,
    /// 原文传输恢复窗口，业务保留期由接入配置。
    pub source_retention_ms: u64,
}
