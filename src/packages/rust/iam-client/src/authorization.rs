//! IAM 服务动作预检和原始会话授权。

use reqwest::{Method, header::HeaderMap};
use serde::Deserialize;
use serde_json::Value;
use spx_http::{Code, Envelope};
use uuid::Uuid;

use crate::{Decision, Iam, IamError, client::read_json, types::AuthorizeRequest};

#[derive(Deserialize)]
struct AllowedActions {
    keys: Vec<String>,
}

impl Iam {
    /// 校验服务凭据及部署所需动作。请求失败时启动调用方可明确区分配置拒绝和暂时不可用。
    pub async fn validate_actions(&self, required: &[&str]) -> Result<(), IamError> {
        let response = self
            .client
            .get(
                self.origin
                    .join("/api/v1/iam/permission-catalog")
                    .map_err(|_| IamError::Configuration)?,
            )
            .bearer_auth(&self.token)
            .send()
            .await
            .map_err(|_| IamError::Unavailable)?;
        match response.status().as_u16() {
            401 | 403 => return Err(IamError::MissingActions),
            200 => {}
            _ => return Err(IamError::Unavailable),
        }
        let envelope: Envelope<AllowedActions> = read_json(response, 1024 * 1024).await?;
        if envelope.code != Code::Ok || envelope.request_id.is_nil() {
            return Err(IamError::Unavailable);
        }
        if required
            .iter()
            .any(|key| !envelope.data.keys.iter().any(|candidate| candidate == key))
        {
            return Err(IamError::MissingActions);
        }
        Ok(())
    }

    /// 发送原始会话与请求上下文，校验状态、结果码和返回的身份标识。
    pub async fn authorize(
        &self,
        method: &Method,
        path_and_query: &str,
        headers: &HeaderMap,
        action: &'static str,
    ) -> Result<Decision, IamError> {
        let header = |name: &str| {
            headers
                .get(name)
                .and_then(|value| value.to_str().ok())
                .unwrap_or_default()
        };
        let response = self
            .client
            .post(
                self.origin
                    .join("/api/v1/iam/authorize")
                    .map_err(|_| IamError::Configuration)?,
            )
            .bearer_auth(&self.token)
            .json(&AuthorizeRequest {
                action,
                cookie: header("cookie"),
                csrf_token: header("x-csrf-token"),
                method: method.as_str(),
                origin: header("origin"),
                path: path_and_query,
            })
            .send()
            .await
            .map_err(|_| IamError::Unavailable)?;
        let status = response.status().as_u16();
        let header_request_id = response
            .headers()
            .get("x-request-id")
            .and_then(|value| value.to_str().ok())
            .and_then(|value| Uuid::parse_str(value).ok())
            .filter(|id| !id.is_nil());
        let envelope: Envelope<Value> = read_json(response, 64 * 1024).await?;
        if envelope.request_id.is_nil() || envelope.code.definition().status != status {
            return Err(IamError::Unavailable);
        }
        let upstream_request_id = header_request_id.unwrap_or(envelope.request_id);
        if matches!(status, 401 | 403 | 429) && envelope.data.is_null() {
            return Err(IamError::Denied {
                code: envelope.code,
                upstream_request_id,
            });
        }
        if envelope.code != Code::Ok {
            return Err(IamError::Unavailable);
        }
        let decision: Decision =
            serde_json::from_value(envelope.data).map_err(|_| IamError::Unavailable)?;
        if !decision.allowed
            || decision.decision_id.is_nil()
            || decision.principal.user_id.is_nil()
            || decision.principal.session_id.is_nil()
        {
            return Err(IamError::Unavailable);
        }
        Ok(decision)
    }
}
