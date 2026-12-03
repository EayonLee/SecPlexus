//! Ingest 持有的 PostgreSQL 连接池及仓储错误。

mod audit;
pub mod event_store;
mod inputs;
mod kafka;
mod parsing_rules;

use sqlx::PgPool;
use thiserror::Error;

use self::audit::queue_audit;
pub use self::{
    audit::PendingAudit,
    parsing_rules::{NewRule, Rule, RuleSummary},
};
pub(crate) use self::{inputs::InputFilter, kafka::KafkaSnapshot};

/// PostgreSQL 数据访问错误，公开消息不含数据库正文。
#[derive(Debug, Error)]
pub enum RepositoryError {
    /// 已经安装的旧基线需要显式停机切换。
    #[error(
        "PostgreSQL has the previous Ingest schema. Select a separate development database or follow the Ingest cutover plan"
    )]
    LegacySchema,
    /// 应用 SQLx 迁移失败。
    #[error("Ingest migration failed")]
    Migration(#[from] sqlx::migrate::MigrateError),
    /// 仓储 I/O 失败。
    #[error("PostgreSQL operation failed")]
    Database(#[source] sqlx::Error),
    /// 唯一、外键或乐观版本约束冲突。
    #[error("The rule name, version, or binding conflicts with an existing record")]
    Conflict,
    /// 数据接入的配置或绑定无法写入。
    #[error("Invalid input configuration")]
    InvalidInput,
    /// 指定接入不存在。
    #[error("Input not found")]
    NotFound,
}

impl From<sqlx::Error> for RepositoryError {
    fn from(error: sqlx::Error) -> Self {
        if error
            .as_database_error()
            .is_some_and(|cause| cause.is_unique_violation() || cause.is_foreign_key_violation())
        {
            Self::Conflict
        } else {
            Self::Database(error)
        }
    }
}

/// 持有由部署入口装配的 Ingest 原生 SQLx 连接池。
#[derive(Clone)]
pub struct Repository {
    pool: PgPool,
}

impl Repository {
    /// 从已建立的连接池装配仓库。
    pub fn new(pool: PgPool) -> Self {
        Self { pool }
    }

    /// 检查连接和规则表是否可读。
    pub async fn check(&self) -> Result<(), RepositoryError> {
        sqlx::query("SELECT 1 FROM ingest.parsing_rules LIMIT 1")
            .execute(&self.pool)
            .await?;
        Ok(())
    }
}
