//! IAM HTTP 协议对象。

use std::collections::BTreeMap;

use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use uuid::Uuid;

/// 与指定请求对应的 IAM 允许决定。
#[derive(Deserialize)]
pub struct Decision {
    pub(super) allowed: bool,
    /// 由 IAM 分配的决定标识。
    pub decision_id: Uuid,
    /// 已校验的用户和会话。
    pub principal: Principal,
}

/// IAM 认证后的原始调用人。
#[derive(Deserialize)]
pub struct Principal {
    /// 用户 UUID。
    pub user_id: Uuid,
    /// 身份会话 UUID。
    pub session_id: Uuid,
}

#[derive(Serialize)]
pub(super) struct AuthorizeRequest<'a> {
    pub(super) action: &'a str,
    pub(super) cookie: &'a str,
    pub(super) csrf_token: &'a str,
    pub(super) method: &'a str,
    pub(super) origin: &'a str,
    pub(super) path: &'a str,
}

/// 平台服务提交给 IAM 的审计事实。
#[derive(Deserialize, Serialize)]
pub struct AuditEvent {
    /// 幂等事件 ID。出箱投递时填入已持久化的标识。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub event_id: Option<Uuid>,
    /// 事实发生的 UTC 时间。出箱重投保持原录入时间。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub occurred_at: Option<DateTime<Utc>>,
    /// 权限目录中的业务动作。
    pub action: String,
    /// 被操作的业务资源类型。
    pub target_type: String,
    /// 资源 UUID，无法确定具体目标时留空。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub target_id: Option<Uuid>,
    /// 业务操作结果。
    pub outcome: AuditOutcome,
    /// 已脱敏的失败原因。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reason: Option<String>,
    /// 本次业务请求的关联 UUID。
    pub request_id: Uuid,
    /// IAM 授权决定标识。未经授权的事件可省略。
    #[serde(skip_serializing_if = "Option::is_none")]
    pub decision_id: Option<Uuid>,
    /// 可信服务附带的诊断信息，禁止包含凭据。
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub metadata: BTreeMap<String, Value>,
}

/// 按 IAM 审计契约报告业务结果。
#[derive(Deserialize, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum AuditOutcome {
    /// 业务操作成功。
    Success,
    /// 策略拒绝操作。
    Denied,
    /// 操作未成功完成。
    Failure,
}

#[cfg(test)]
mod tests {
    use super::*;
    use spx_http::{Code, Envelope};

    #[test]
    fn reads_the_same_iam_protocol_fixtures_as_go() {
        let fixtures: Value = serde_json::from_str(include_str!(
            "../../../../apps/iam/schema/service/fixtures.json"
        ))
        .unwrap();
        let allowed: Envelope<Decision> =
            serde_json::from_value(fixtures["allowed"].clone()).unwrap();
        assert_eq!(allowed.code, Code::Ok);
        assert!(allowed.data.allowed);
        assert_eq!(
            allowed.data.principal.user_id.to_string(),
            "00000000-0000-4000-8000-000000000003"
        );
        let audit: AuditEvent = serde_json::from_value(fixtures["audit"].clone()).unwrap();
        let encoded = serde_json::to_value(audit).unwrap();
        assert_eq!(encoded, fixtures["audit"]);
    }
}
