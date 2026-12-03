//! IAM HTTP 客户端装配、有限响应及安全错误。

use std::time::Duration;

use spx_http::Code;
use thiserror::Error;
use url::Url;
use uuid::Uuid;

/// 持有服务凭据和可复用 HTTP 连接的 IAM 客户端。
#[derive(Clone)]
pub struct Iam {
    pub(super) origin: Url,
    pub(super) token: String,
    pub(super) client: reqwest::Client,
}

/// IAM 协议调用的稳定结果分类。
#[derive(Debug, Error)]
pub enum IamError {
    /// 服务地址、凭据或请求无法建立。
    #[error("Invalid IAM service configuration")]
    Configuration,
    /// IAM 未返回可验证的协议响应。
    #[error("IAM service unavailable")]
    Unavailable,
    /// IAM 没有为该服务凭据授予一项或多项启动所需的动作。
    #[error("IAM service permissions are not configured")]
    MissingActions,
    /// IAM 确认拒绝原始会话或指定动作。
    #[error("IAM denied access")]
    Denied {
        /// IAM 返回的稳定拒绝码。
        code: Code,
        /// 上游关联标识。
        upstream_request_id: Uuid,
    },
    /// IAM 确认审计内容不可接受，原样重试无效。
    #[error("IAM rejected the audit event")]
    InvalidAudit,
}

impl Iam {
    /// 构建有限时、禁止重定向及环境代理的服务客户端。
    pub fn new(origin: Url, token: String) -> Result<Self, IamError> {
        if origin.host().is_none()
            || !matches!(origin.scheme(), "http" | "https")
            || !origin.username().is_empty()
            || origin.password().is_some()
            || origin.query().is_some()
            || origin.fragment().is_some()
            || origin.path() != "/"
            || !(32..=512).contains(&token.len())
        {
            return Err(IamError::Configuration);
        }
        let _ = rustls::crypto::ring::default_provider().install_default();
        let client = reqwest::Client::builder()
            .redirect(reqwest::redirect::Policy::none())
            .connect_timeout(Duration::from_secs(3))
            .timeout(Duration::from_secs(5))
            .no_proxy()
            .build()
            .map_err(|_| IamError::Configuration)?;
        Ok(Self {
            origin,
            token,
            client,
        })
    }
}

pub(super) async fn read_json<T>(
    mut response: reqwest::Response,
    limit: usize,
) -> Result<T, IamError>
where
    T: serde::de::DeserializeOwned,
{
    let media = response
        .headers()
        .get(reqwest::header::CONTENT_TYPE)
        .and_then(|header| header.to_str().ok())
        .and_then(|value| value.split(';').next());
    if !media.is_some_and(|value| value.trim().eq_ignore_ascii_case("application/json")) {
        return Err(IamError::Unavailable);
    }
    let mut bytes = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|_| IamError::Unavailable)? {
        if bytes.len().saturating_add(chunk.len()) > limit {
            return Err(IamError::Unavailable);
        }
        bytes.extend_from_slice(&chunk);
    }
    serde_json::from_slice(&bytes).map_err(|_| IamError::Unavailable)
}
