//! ClickHouse 归档连接、批次与结构检查。

use std::time::Duration;

use serde::Deserialize;

use crate::{archive::ArchiveLimits, repository::event_store::EventStore};

use super::{ConfigError, duration};

/// Ingest Event 归档对 ClickHouse 的连接配置和操作时限。
#[derive(Deserialize)]
pub struct ClickHouse {
    #[serde(flatten)]
    transport: spx_connections::clickhouse::ClickHouse,
    timeout: String,
}

impl ClickHouse {
    /// 创建 Event 表仓库，表名、列与写入语义由 Ingest 管理。
    pub fn store(&self) -> Result<EventStore, ConfigError> {
        Ok(EventStore::new(
            self.transport.client()?,
            self.transport.database(),
            duration(&self.timeout, "clickhouse.timeout")?,
        )?)
    }
}

/// Event 写入器的批次容量和结构检查周期。
#[derive(Deserialize)]
pub struct ArchiveSettings {
    health_port: String,
    batch_records: usize,
    batch_bytes: usize,
    check_interval: String,
}

impl ArchiveSettings {
    /// 本机只读就绪探针使用的端口，必须可用于同一工作区的归档角色。
    pub fn health_port(&self) -> Result<u16, ConfigError> {
        self.health_port
            .parse::<u16>()
            .ok()
            .filter(|port| *port > 0)
            .ok_or(ConfigError::Setting("events.health_port"))
    }

    /// 校验批次的消息数量和累计字节数。
    pub fn limits(&self) -> Result<ArchiveLimits, ConfigError> {
        if self.batch_records == 0 || self.batch_bytes == 0 {
            return Err(ConfigError::Setting("events.batch_records/batch_bytes"));
        }
        Ok(ArchiveLimits {
            batch_records: self.batch_records,
            batch_bytes: self.batch_bytes,
            ..ArchiveLimits::default()
        })
    }

    /// 返回 ClickHouse 结构检查间隔。
    pub fn check_interval(&self) -> Result<Duration, ConfigError> {
        Ok(duration(&self.check_interval, "events.check_interval")?)
    }
}
