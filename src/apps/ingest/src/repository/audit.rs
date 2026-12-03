//! 在业务事务内写入审计事实，异步投递时按稳定标识确认。

use chrono::{DateTime, Utc};
use serde_json::Value;
use sqlx::{FromRow, Postgres, Transaction};
use uuid::Uuid;

use super::{Repository, RepositoryError};

/// 业务事务已提交、等待 IAM 接收的审计事件。
#[derive(FromRow)]
pub struct PendingAudit {
    /// 审计幂等标识，重试保持不变。
    pub id: Uuid,
    /// 符合 IAM 审计协议的业务内容。
    pub event: Value,
    /// 业务事务入箱的 UTC 时间。
    pub queued_at: DateTime<Utc>,
}

impl Repository {
    /// 按入箱时间和标识读取有界待投递批次。
    pub async fn pending_audit(&self) -> Result<Vec<PendingAudit>, RepositoryError> {
        Ok(
            sqlx::query_file_as!(PendingAudit, "sql/queries/audit/list_pending.sql")
                .fetch_all(&self.pool)
                .await?,
        )
    }

    /// 标记永久拒绝以供排查，或删除已获 IAM 确认的记录。
    pub async fn finish_audit(&self, id: Uuid, rejected: bool) -> Result<(), RepositoryError> {
        if rejected {
            sqlx::query!("UPDATE ingest.audit_outbox SET rejected_at = now() WHERE id = $1 AND rejected_at IS NULL", id)
                .execute(&self.pool)
                .await?;
        } else {
            sqlx::query!("DELETE FROM ingest.audit_outbox WHERE id = $1", id)
                .execute(&self.pool)
                .await?;
        }
        Ok(())
    }
}

pub(super) async fn queue_audit(
    tx: &mut Transaction<'_, Postgres>,
    audit: &Value,
) -> Result<(), RepositoryError> {
    sqlx::query!(
        "INSERT INTO ingest.audit_outbox (id, event) VALUES ($1, $2)",
        Uuid::new_v4(),
        audit
    )
    .execute(&mut **tx)
    .await?;
    Ok(())
}
