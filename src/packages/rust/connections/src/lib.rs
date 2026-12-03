//! 平台共享依赖的连接参数、传输安全和客户端装配。各模块持有业务数据及原生驱动操作。
#![deny(missing_docs)]

use thiserror::Error;

#[cfg(feature = "clickhouse")]
pub mod clickhouse;
#[cfg(feature = "kafka")]
pub mod kafka;
#[cfg(feature = "postgres")]
pub mod postgres;
#[cfg(feature = "redis")]
pub mod redis;

/// 面向运行日志的连接错误，Display 只包含阶段和字段名。
#[derive(Debug, Error)]
pub enum ConnectionError {
    /// 共享连接配置无法解析。
    #[error(transparent)]
    Config(#[from] spx_config::Error),
    /// 单个连接字段缺失或无效。
    #[error("Invalid connection setting {0}")]
    Setting(&'static str),
    /// PostgreSQL 连接池创建失败。
    #[cfg(feature = "postgres")]
    #[error("Could not connect to PostgreSQL")]
    Postgres(#[from] sqlx::Error),
}
