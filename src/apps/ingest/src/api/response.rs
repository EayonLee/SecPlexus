//! 请求标识与平台 JSON 响应边界。

use axum::{
    body::Body,
    extract::rejection::JsonRejection,
    http::{HeaderValue, Request, StatusCode, header},
    middleware::Next,
    response::{IntoResponse, Response},
};
use spx_http::{
    Code, FieldError,
    axum::{failure, framework_rejection, request_id},
};

use crate::parsing_rules::preview::{PreviewError, PreviewResult};
use crate::{inputs::ReceiveError, repository::RepositoryError};

pub(super) async fn render_problem(req: Request<Body>, next: Next) -> Response {
    let request_id = request_id(&req);
    let mut response = next.run(req).await;
    let mut response = if let Some(problem) = response.extensions_mut().remove::<ApiProblem>() {
        failure(request_id, problem.code, problem.fields)
    } else {
        framework_rejection(request_id, response)
    };
    response.headers_mut().insert(
        header::X_CONTENT_TYPE_OPTIONS,
        HeaderValue::from_static("nosniff"),
    );
    response
}

pub(super) enum ApiError {
    Invalid,
    Unauthorized,
    RateLimited,
    Conflict,
    TooLarge,
    Unsupported,
    NotFound,
    Unavailable,
    PreviewFailed(PreviewResult),
}

impl ApiError {
    pub(super) fn json(error: JsonRejection) -> Self {
        match error.status() {
            StatusCode::PAYLOAD_TOO_LARGE => Self::TooLarge,
            StatusCode::UNSUPPORTED_MEDIA_TYPE => Self::Unsupported,
            _ => Self::Invalid,
        }
    }
}

impl From<PreviewError> for ApiError {
    fn from(error: PreviewError) -> Self {
        match error {
            PreviewError::Invalid => Self::Invalid,
            PreviewError::TooLarge => Self::TooLarge,
            PreviewError::Unavailable => Self::Unavailable,
        }
    }
}

impl From<RepositoryError> for ApiError {
    fn from(error: RepositoryError) -> Self {
        match error {
            RepositoryError::Conflict => Self::Conflict,
            RepositoryError::InvalidInput => Self::Invalid,
            RepositoryError::NotFound => Self::NotFound,
            _ => Self::Unavailable,
        }
    }
}

impl From<ReceiveError> for ApiError {
    fn from(error: ReceiveError) -> Self {
        match error {
            ReceiveError::NotFound => Self::NotFound,
            ReceiveError::Unauthorized => Self::Unauthorized,
            _ => Self::Unavailable,
        }
    }
}

#[derive(Clone)]
struct ApiProblem {
    code: Code,
    fields: Vec<FieldError>,
}

impl IntoResponse for ApiError {
    fn into_response(self) -> Response {
        let mut fields = Vec::new();
        let code = match self {
            Self::Invalid => Code::InvalidRequest,
            Self::Unauthorized => Code::Unauthenticated,
            Self::RateLimited => Code::RateLimited,
            Self::Conflict => Code::Conflict,
            Self::TooLarge => Code::PayloadTooLarge,
            Self::Unsupported => Code::UnsupportedMediaType,
            Self::NotFound => Code::NotFound,
            Self::Unavailable => Code::ServiceUnavailable,
            Self::PreviewFailed(result) => {
                fields = result.field_errors();
                Code::InvalidRequest
            }
        };
        // 在外层补入请求标识，在此先保留真实 HTTP 状态。
        let mut response = StatusCode::from_u16(code.definition().status)
            .unwrap_or(StatusCode::INTERNAL_SERVER_ERROR)
            .into_response();
        response
            .extensions_mut()
            .insert(ApiProblem { code, fields });
        response
    }
}
