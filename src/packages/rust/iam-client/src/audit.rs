//! IAM 审计 HTTP 投递。

use crate::{AuditEvent, Iam, IamError};

impl Iam {
    /// 向 IAM 提交应用拥有的审计事件，幂等标识由调用方提供。
    pub async fn deliver_audit(&self, event: &AuditEvent) -> Result<(), IamError> {
        let response = self
            .client
            .post(
                self.origin
                    .join("/api/v1/iam/audit-events")
                    .map_err(|_| IamError::Configuration)?,
            )
            .bearer_auth(&self.token)
            .json(event)
            .send()
            .await
            .map_err(|_| IamError::Unavailable)?;
        match response.status().as_u16() {
            200 | 204 => Ok(()),
            400 | 413 | 422 => Err(IamError::InvalidAudit),
            _ => Err(IamError::Unavailable),
        }
    }
}
