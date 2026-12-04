//! Axum 的请求标识和公共返回结构接线。

use axum::{
    Json,
    body::Body,
    http::{HeaderValue, Request, StatusCode, header},
    middleware::Next,
    response::{IntoResponse, Response},
};
use serde::Serialize;
use tower_http::request_id::RequestId;
use uuid::Uuid;

use crate::{Code, Envelope, FieldError};

/// 转发合法的请求标识。上游的非 UUID 或空 UUID 由 Tower 重新生成。
pub async fn validate_request_id(mut request: Request<Body>, next: Next) -> Response {
    if let Some(id) = request.headers().get("x-request-id")
        && id
            .to_str()
            .ok()
            .and_then(|value| Uuid::parse_str(value).ok())
            .is_none_or(|value| value.is_nil())
    {
        request.headers_mut().remove("x-request-id");
    }
    next.run(request).await
}

/// 读取 Tower 提供的 UUID。调用方应先安装 SetRequestIdLayer。
pub fn request_id(req: &Request<Body>) -> Uuid {
    req.extensions()
        .get::<RequestId>()
        .and_then(|id| id.header_value().to_str().ok())
        .and_then(|value| Uuid::parse_str(value).ok())
        .unwrap_or_else(Uuid::new_v4)
}

/// 返回普通成功响应。调用方传入成功状态，如 200 或 201。
pub fn success(request_id: Uuid, status: StatusCode, data: impl Serialize) -> Response {
    response(status, Envelope::new(Code::Ok, request_id, data))
}

/// 使用结果码目录构造失败响应。错误正文只包含稳定反馈及字段问题。
pub fn failure(request_id: Uuid, code: Code, fields: Vec<FieldError>) -> Response {
    let status =
        StatusCode::from_u16(code.definition().status).unwrap_or(StatusCode::INTERNAL_SERVER_ERROR);
    let mut envelope = Envelope::new(code, request_id, ());
    envelope.field_errors = fields;
    response(status, envelope)
}

/// Converts framework-generated rejections into the platform envelope.
///
/// Auth and business JSON already carry their own result code. Successful raw
/// responses and empty 204 responses retain the endpoint-specific contract.
pub fn framework_rejection(request_id: Uuid, response: Response) -> Response {
    if response
        .headers()
        .get(header::CONTENT_TYPE)
        .is_some_and(|value| value.as_bytes().starts_with(b"application/json"))
    {
        return response;
    }
    let code = match response.status() {
        StatusCode::BAD_REQUEST | StatusCode::UNPROCESSABLE_ENTITY => Code::InvalidRequest,
        StatusCode::NOT_FOUND => Code::NotFound,
        StatusCode::METHOD_NOT_ALLOWED => Code::MethodNotAllowed,
        StatusCode::PAYLOAD_TOO_LARGE => Code::PayloadTooLarge,
        StatusCode::UNSUPPORTED_MEDIA_TYPE => Code::UnsupportedMediaType,
        _ => return response,
    };
    let mut rejection = failure(request_id, code, Vec::new());
    if let Some(allow) = response.headers().get(header::ALLOW) {
        rejection.headers_mut().insert(header::ALLOW, allow.clone());
    }
    rejection
}

fn response<T: Serialize>(status: StatusCode, body: Envelope<T>) -> Response {
    let request_id = body.request_id;
    let mut response = Json(body).into_response();
    if response.status() == StatusCode::OK {
        *response.status_mut() = status;
    } else {
        // Axum's status tuple would replace a JSON encoding error with the caller's status.
        response = Json(Envelope::new(Code::InternalError, request_id, ())).into_response();
        *response.status_mut() = StatusCode::INTERNAL_SERVER_ERROR;
    }
    response
        .headers_mut()
        .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
    response
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn serialization_failure_uses_the_platform_error_without_exposing_details() {
        struct InvalidPayload;

        impl Serialize for InvalidPayload {
            fn serialize<S: serde::Serializer>(&self, _: S) -> Result<S::Ok, S::Error> {
                Err(serde::ser::Error::custom("fixture-private-encoding-detail"))
            }
        }

        let id = Uuid::new_v4();
        let response = success(id, StatusCode::CREATED, InvalidPayload);
        assert_eq!(response.status(), StatusCode::INTERNAL_SERVER_ERROR);
        assert_eq!(response.headers()[header::CACHE_CONTROL], "no-store");
        let body = axum::body::to_bytes(response.into_body(), 4096)
            .await
            .unwrap();
        let envelope: Envelope<Option<serde_json::Value>> = serde_json::from_slice(&body).unwrap();
        assert_eq!(envelope.code, Code::InternalError);
        assert_eq!(envelope.request_id, id);
        assert!(envelope.data.is_none());
        assert!(!String::from_utf8_lossy(&body).contains("fixture-private-encoding-detail"));
    }

    #[tokio::test]
    async fn writes_the_same_platform_response_as_go() {
        let fixture: serde_json::Value =
            serde_json::from_str(include_str!("../../../contracts/http-result.fixture.json"))
                .unwrap();
        let id: Uuid = serde_json::from_value(fixture["request_id"].clone()).unwrap();
        let created = success(
            id,
            StatusCode::CREATED,
            serde_json::json!({ "name": "sample" }),
        );
        let invalid = failure(
            id,
            Code::InvalidRequest,
            vec![FieldError {
                field: "samples[1]".into(),
                code: "sample_too_long".into(),
                limit: Some(500),
                actual: Some(501),
            }],
        );
        for (name, response) in [("created", created), ("invalid", invalid)] {
            let expected = &fixture[name];
            assert_eq!(
                Some(u64::from(response.status().as_u16())),
                expected["status"].as_u64()
            );
            assert_eq!(response.headers()[header::CACHE_CONTROL], "no-store");
            let body = axum::body::to_bytes(response.into_body(), 4096)
                .await
                .unwrap();
            assert_eq!(
                serde_json::from_slice::<serde_json::Value>(&body).unwrap(),
                expected["body"]
            );
        }
    }
}
