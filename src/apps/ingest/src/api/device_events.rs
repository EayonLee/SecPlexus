//! HTTP 设备令牌、接收限额与确认响应。

use axum::{
    Json,
    body::{Body, to_bytes},
    extract::{Path, State},
    http::{Request, StatusCode, header},
    response::{IntoResponse, Response},
};
use serde_json::json;
use uuid::Uuid;

use super::{StateData, response::ApiError};

pub(super) async fn receive_http(
    State(state): State<StateData>,
    Path(id): Path<Uuid>,
    request: Request<Body>,
) -> Result<Response, ApiError> {
    let content = request
        .headers()
        .get(header::CONTENT_TYPE)
        .map(|value| value.to_str())
        .transpose()
        .map_err(|_| ApiError::Unsupported)?
        .and_then(|value| value.split(';').next())
        .unwrap_or("application/json");
    let mode = match content.trim() {
        "application/json" => 1,
        "application/x-ndjson" | "application/ndjson" | "text/plain" => 2,
        _ => return Err(ApiError::Unsupported),
    };
    let token = request
        .headers()
        .get(header::AUTHORIZATION)
        .and_then(|value| value.to_str().ok())
        .and_then(|value| value.split_once(' '))
        .filter(|(scheme, _)| scheme.eq_ignore_ascii_case("Bearer"))
        .map(|(_, token)| token.trim())
        .filter(|token| !token.is_empty())
        .ok_or(ApiError::Unauthorized)?;
    let _permit = state.http_slots.clone().try_acquire_owned().map_err(|_| {
        state.observation.receive_rejection("http_busy");
        ApiError::Unavailable
    })?;
    let input = state
        .receiver
        .http_target(&state.repository, id, token)
        .await?;
    match state
        .observation
        .allow(id, state.request_rate, state.burst)
        .await
    {
        Some(true) => {}
        Some(false) => {
            state.observation.receive_rejection("http_rate_limited");
            return Err(ApiError::RateLimited);
        }
        None => {
            state
                .observation
                .receive_rejection("http_rate_limit_unavailable");
            return Err(ApiError::Unavailable);
        }
    }
    let body = to_bytes(request.into_body(), state.http_body_bytes)
        .await
        .map_err(|_| ApiError::TooLarge)?;
    let raw = body.as_ref();
    let records = if mode == 1 {
        // JSON 数组仍是一条来源报文，由解析规则决定产生多少事件。
        if raw.iter().all(u8::is_ascii_whitespace) {
            return Err(ApiError::Invalid);
        }
        vec![raw]
    } else {
        raw.split(|byte| *byte == b'\n')
            .map(|line| line.strip_suffix(b"\r").unwrap_or(line))
            .filter(|line| !line.iter().all(u8::is_ascii_whitespace))
            .take(1001)
            .collect::<Vec<_>>()
    };
    if records.is_empty() {
        return Err(ApiError::Invalid);
    }
    if records.len() > 1000 {
        return Err(ApiError::TooLarge);
    }
    let mut accepted = 0;
    let mut skipped = 0;
    for raw in &records {
        match state.receiver.receive(&input, raw.to_vec()).await {
            Ok(true) => skipped += 1,
            Ok(false) => accepted += 1,
            Err(_) => break,
        }
    }
    let confirmed = accepted + skipped;
    let counts =
        Json(json!({"accepted":accepted,"skipped":skipped,"rejected":records.len()-confirmed}));
    if confirmed == 0 {
        Ok((
            StatusCode::SERVICE_UNAVAILABLE,
            [(header::RETRY_AFTER, "1")],
            counts,
        )
            .into_response())
    } else {
        Ok((StatusCode::ACCEPTED, counts).into_response())
    }
}
