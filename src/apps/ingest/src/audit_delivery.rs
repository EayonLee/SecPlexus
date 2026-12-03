//! 把事务出箱中的审计事实交给 IAM 并跟踪结果。

use std::{error::Error, time::Duration};

use crate::repository::Repository;
use spx_iam_client::AuditEvent;

/// 批量转发已提交的事实。失败时保留出箱记录供下次重试。
pub async fn deliver_audit(repository: Repository, iam: spx_iam_client::Iam) {
    let mut interval = tokio::time::interval(Duration::from_secs(5));
    interval.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);
    let mut failed = false;
    loop {
        interval.tick().await;
        let batch = async {
            for row in repository.pending_audit().await? {
                let mut event: AuditEvent = match serde_json::from_value(row.event) {
                    Ok(event) => event,
                    Err(_) => {
                        repository.finish_audit(row.id, true).await?;
                        tracing::warn!(event = "audit.delivery_rejected", audit_id = %row.id, "Audit event needs review");
                        continue;
                    }
                };
                // 事务重投沿用原出箱身份和事实时间。
                event.event_id = Some(row.id);
                event.occurred_at = Some(row.queued_at);
                match iam.deliver_audit(&event).await {
                    Ok(()) => repository.finish_audit(row.id, false).await?,
                    Err(spx_iam_client::IamError::InvalidAudit) => {
                        repository.finish_audit(row.id, true).await?;
                        tracing::warn!(event="audit.delivery_rejected", audit_id=%row.id, "Audit event needs review");
                    }
                    Err(error) => return Err(Box::<dyn Error + Send + Sync>::from(error)),
                }
            }
            Ok::<_, Box<dyn Error + Send + Sync>>(())
        }.await;
        if batch.is_ok() && failed {
            tracing::info!(
                event = "audit.delivery_recovered",
                "Ingest audit delivery recovered"
            );
        }
        if batch.is_err() && !failed {
            tracing::warn!(
                event = "audit.delivery_failed",
                "Could not deliver Ingest audit events"
            );
        }
        failed = batch.is_err();
    }
}
