//! 业务路由的 IAM 动作绑定及审计事实。设备推送走独立鉴权。

use std::sync::Arc;

use axum::{
    body::Body,
    extract::{FromRequestParts, Path, State},
    http::{Method, Request},
    middleware::Next,
    response::{IntoResponse, Response},
};
use serde_json::{Value, json};
use spx_http::axum::{failure, request_id};
use spx_iam_client::{AuditEvent, AuditOutcome, Decision, Iam, IamError};
use uuid::Uuid;

use super::response::ApiError;

use spx_iam_client::permissions::{
    INGEST_EVENTS_DOWNLOAD_RAW, INGEST_EVENTS_READ, INGEST_EVENTS_READ_RAW, INGEST_INPUT_READ,
    INGEST_PARSING_RULE_READ,
};
pub(super) use spx_iam_client::permissions::{
    INGEST_INPUT_WRITE as INPUT_WRITE, INGEST_PARSING_RULE_WRITE as RULE_WRITE,
};

#[derive(Clone)]
pub(super) struct Actor {
    pub(super) request_id: Uuid,
    decision: Arc<Decision>,
}

pub(super) async fn authorize_rule(
    State(iam): State<Iam>,
    req: Request<Body>,
    next: Next,
) -> Response {
    let action = if req.method() == Method::GET || req.method() == Method::HEAD {
        INGEST_PARSING_RULE_READ
    } else {
        RULE_WRITE
    };
    authorize(iam, req, next, action, None).await
}

pub(super) async fn authorize_event(
    State(iam): State<Iam>,
    req: Request<Body>,
    next: Next,
) -> Response {
    let (mut parts, body) = req.into_parts();
    let target = Path::<Uuid>::from_request_parts(&mut parts, &())
        .await
        .ok()
        .map(|path| path.0)
        .filter(|id| !id.is_nil());
    authorize(
        iam,
        Request::from_parts(parts, body),
        next,
        INGEST_EVENTS_READ,
        target,
    )
    .await
}

pub(super) async fn authorize_input(
    State(iam): State<Iam>,
    req: Request<Body>,
    next: Next,
) -> Response {
    let action = if req.method() == Method::GET || req.method() == Method::HEAD {
        INGEST_INPUT_READ
    } else {
        INPUT_WRITE
    };
    authorize(iam, req, next, action, None).await
}

// 审计目标必须属于 IAM 的资源目录。来源记录由数据接入拥有。
struct ReadAuditTarget {
    kind: &'static str,
    id: Uuid,
    source_record_id: Option<Uuid>,
}

/// 原文授权独立于事件/接入读取，且下载使用单独权限。
pub(super) async fn authorize_raw(
    State(iam): State<Iam>,
    req: Request<Body>,
    next: Next,
) -> Response {
    let (mut parts, body) = req.into_parts();
    let event = !parts.uri.path().contains("/source-records/");
    let download = parts.uri.path().ends_with("/download");
    let action = if download {
        INGEST_EVENTS_DOWNLOAD_RAW
    } else {
        INGEST_EVENTS_READ_RAW
    };
    let target = if event {
        Path::<Uuid>::from_request_parts(&mut parts, &())
            .await
            .ok()
            .map(|Path(id)| ReadAuditTarget {
                kind: "event",
                id,
                source_record_id: None,
            })
    } else {
        Path::<(Uuid, Uuid)>::from_request_parts(&mut parts, &())
            .await
            .ok()
            .map(|Path((id, record))| ReadAuditTarget {
                kind: "input",
                id,
                source_record_id: Some(record),
            })
    };
    let Some(target) = target.filter(|target| {
        !target.id.is_nil() && target.source_record_id.is_none_or(|id| !id.is_nil())
    }) else {
        return ApiError::Invalid.into_response();
    };
    let mut req = Request::from_parts(parts, body);
    let request_id = request_id(&req);
    let uri = req
        .extensions()
        .get::<axum::extract::OriginalUri>()
        .map(|uri| &uri.0)
        .unwrap_or(req.uri());
    let path = uri
        .path_and_query()
        .map_or(uri.path(), |value| value.as_str());
    let access = if event {
        INGEST_EVENTS_READ
    } else {
        INGEST_INPUT_READ
    };
    for permission in [access, action] {
        match iam
            .authorize(req.method(), path, req.headers(), permission)
            .await
        {
            Ok(_) if permission == access => {}
            Ok(decision) => {
                let decision = Arc::new(decision);
                req.extensions_mut().insert(Actor {
                    request_id,
                    decision: Arc::clone(&decision),
                });
                let response = next.run(req).await;
                let outcome = if response.status().is_success() {
                    AuditOutcome::Success
                } else {
                    AuditOutcome::Failure
                };
                let logged =
                    write_read_audit(&iam, request_id, action, target, Some(&decision), outcome)
                        .await;
                return if response.status().is_success() && !logged {
                    ApiError::Unavailable.into_response()
                } else {
                    response
                };
            }
            Err(IamError::Denied {
                code,
                upstream_request_id,
            }) => {
                tracing::warn!(event = "ingest.authorization.denied", %request_id, %upstream_request_id, permission, "IAM denied access");
                write_read_audit(&iam, request_id, action, target, None, AuditOutcome::Denied)
                    .await;
                return failure(request_id, code, Vec::new());
            }
            Err(_) => {
                tracing::error!(event = "ingest.authorization.unavailable", %request_id, permission, "Could not authorize access");
                return ApiError::Unavailable.into_response();
            }
        }
    }
    ApiError::Unavailable.into_response()
}

async fn authorize(
    iam: Iam,
    mut req: Request<Body>,
    next: Next,
    action: &'static str,
    event_id: Option<Uuid>,
) -> Response {
    let request_id = request_id(&req);
    let uri = req
        .extensions()
        .get::<axum::extract::OriginalUri>()
        .map(|uri| &uri.0)
        .unwrap_or(req.uri());
    match iam
        .authorize(
            req.method(),
            uri.path_and_query()
                .map_or(uri.path(), |value| value.as_str()),
            req.headers(),
            action,
        )
        .await
    {
        Ok(decision) => {
            let decision = Arc::new(decision);
            req.extensions_mut().insert(Actor {
                request_id,
                decision: Arc::clone(&decision),
            });
            let response = next.run(req).await;
            if let Some(id) = event_id
                && (response.status().is_client_error() || response.status().is_server_error())
            {
                audit_event_read(&iam, request_id, id, Some(&decision), AuditOutcome::Failure)
                    .await;
            }
            response
        }
        Err(IamError::Denied {
            code,
            upstream_request_id,
        }) => {
            tracing::warn!(event = "ingest.authorization.denied", %request_id, %upstream_request_id, action,
                status = code.definition().status, "IAM denied access");
            if let Some(id) = event_id {
                audit_event_read(&iam, request_id, id, None, AuditOutcome::Denied).await;
            }
            failure(request_id, code, Vec::new())
        }
        Err(_) => {
            tracing::error!(event = "ingest.authorization.unavailable", %request_id, action, "Could not authorize access");
            ApiError::Unavailable.into_response()
        }
    }
}

async fn audit_event_read(
    iam: &Iam,
    request_id: Uuid,
    event_id: Uuid,
    decision: Option<&Decision>,
    outcome: AuditOutcome,
) {
    write_read_audit(
        iam,
        request_id,
        INGEST_EVENTS_READ,
        ReadAuditTarget {
            kind: "event",
            id: event_id,
            source_record_id: None,
        },
        decision,
        outcome,
    )
    .await;
}

async fn write_read_audit(
    iam: &Iam,
    request_id: Uuid,
    action: &str,
    target: ReadAuditTarget,
    decision: Option<&Decision>,
    outcome: AuditOutcome,
) -> bool {
    let mut metadata = std::collections::BTreeMap::new();
    if let Some(decision) = decision {
        metadata.insert("user_id".into(), json!(decision.principal.user_id));
        metadata.insert("session_id".into(), json!(decision.principal.session_id));
    }
    if let Some(id) = target.source_record_id {
        metadata.insert("source_record_id".into(), json!(id));
    }
    let event = AuditEvent {
        event_id: None,
        occurred_at: None,
        action: action.into(),
        target_type: target.kind.into(),
        target_id: Some(target.id),
        outcome,
        reason: None,
        request_id,
        decision_id: decision.map(|decision| decision.decision_id),
        metadata,
    };
    let logged = tokio::time::timeout(std::time::Duration::from_secs(3), iam.deliver_audit(&event))
        .await
        .is_ok_and(|result| result.is_ok());
    if !logged {
        tracing::error!(event = "audit.write_failed", %request_id, action, "Could not record audit event");
    }
    logged
}

pub(super) fn audit(actor: &Actor, action: &str, target: &str, id: Uuid) -> Value {
    json!({
        "action":action,"target_type":target,"target_id":id,
        "outcome":"success","request_id":actor.request_id,"decision_id":actor.decision.decision_id,
        "metadata":{"user_id":actor.decision.principal.user_id,"session_id":actor.decision.principal.session_id},
    })
}

/// 管理事务提交后记录可关联的变更，持久审计由事务出箱负责。
pub(super) fn log_mutation(
    actor: &Actor,
    action: &str,
    operation: &str,
    target_type: &str,
    target_id: Uuid,
) {
    tracing::info!(
        event = "ingest.management.completed",
        request_id = %actor.request_id,
        user_id = %actor.decision.principal.user_id,
        action,
        operation,
        target_type,
        %target_id,
        outcome = "success",
        "Committed management change"
    );
}
