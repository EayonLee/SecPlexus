//! 数据源管理和设备 HTTP 推送。管理路由与设备令牌使用各自的鉴权入口。

use axum::{
    Extension, Json,
    extract::{Path, Query, RawQuery, State, rejection::JsonRejection},
    http::StatusCode,
    response::Response,
};
use serde::Deserialize;
use serde_json::{Value, json};
use uuid::Uuid;

use axum::{Router, middleware, routing::get};
use spx_http::axum::success;
use spx_iam_client::Iam;

use super::{
    StateData,
    auth::{Actor, INPUT_WRITE, audit, log_mutation},
    default_page_size,
    response::ApiError,
};
use crate::inputs::{InputCreate, InputRecord, InputUpdate};

pub(super) fn routes(iam: Iam) -> Router<StateData> {
    Router::new()
        .route("/inputs", get(list_inputs).post(create_input))
        .route(
            "/inputs/{id}",
            get(get_input).patch(update_input).delete(delete_input),
        )
        .route("/inputs/counts-by-parsing-rule", get(input_counts))
        .route_layer(middleware::from_fn_with_state(
            iam,
            super::auth::authorize_input,
        ))
}

#[derive(Deserialize)]
struct InputList {
    #[serde(default)]
    q: String,
    #[serde(default = "default_page_size")]
    limit: u16,
    #[serde(default)]
    offset: u32,
    parsing_rule_id: Option<Uuid>,
    protocol: Option<crate::inputs::Protocol>,
    status: Option<InputStatus>,
    name: Option<String>,
    syslog_port: Option<u16>,
}

#[derive(Deserialize)]
#[serde(rename_all = "lowercase")]
enum InputStatus {
    Enabled,
    Disabled,
}

// 显式挑选可返回的字段。configuration 中的设备令牌摘要永远留在仓储边界内。
fn input_response(input: &InputRecord) -> Value {
    json!({
        "id":input.id,"name":input.name,"vendor_name":input.vendor_name,"product_name":input.product_name, "raw_retention":input.configuration.get("raw_retention"),
        "protocol":input.protocol,"parsing_rule_id":input.parsing_rule_id,"enabled":input.enabled,
        "revision":input.revision,"credential_generation":input.credential_generation,
        "created_at":input.created_at,"updated_at":input.updated_at,
        "syslog_port":input.configuration.get("port"),"kafka_topic":input.configuration.get("topic"),
        "kafka_brokers":input.configuration.get("brokers").cloned().unwrap_or_else(|| json!([])),
        "kafka_credential":input.configuration.get("credential"),
        "kafka_start_position":input.configuration.get("start_position"),"observations_ready":false
    })
}

async fn list_inputs(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Query(query): Query<InputList>,
) -> Result<Response, ApiError> {
    if query.q.len() > 512 || !(1..=100).contains(&query.limit) || query.offset > 100_000 {
        return Err(ApiError::Invalid);
    }
    let (items, total) = state
        .repository
        .list_inputs(crate::repository::InputFilter {
            search: &query.q,
            rule: query.parsing_rule_id,
            protocol: query.protocol.map(crate::inputs::Protocol::name),
            enabled: query
                .status
                .map(|status| matches!(status, InputStatus::Enabled)),
            name: query.name.as_deref(),
            port: query.syslog_port,
            limit: query.limit,
            offset: query.offset,
        })
        .await?;
    let items: Vec<_> = items.iter().map(input_response).collect();
    Ok(success(
        actor.request_id,
        StatusCode::OK,
        json!({"items":items,"total":total,"limit":query.limit,"offset":query.offset}),
    ))
}

async fn get_input(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
) -> Result<Response, ApiError> {
    let mut input = input_response(&state.repository.get_input(id).await?);
    let (traffic, diagnostics) = tokio::join!(
        state.observation.traffic(id),
        state.observation.recent_diagnostics(id)
    );
    if let Some(stats) = traffic {
        input["observations_ready"] = json!(true);
        input["stats"] = json!(stats);
    }
    input["recent_diagnostics"] = json!(diagnostics.unwrap_or_default());
    Ok(success(actor.request_id, StatusCode::OK, input))
}

async fn create_input(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    body: Result<Json<InputCreate>, JsonRejection>,
) -> Result<Response, ApiError> {
    let Json(body) = body.map_err(ApiError::json)?;
    let id = Uuid::new_v4();
    let (input, token) = state
        .repository
        .create_input(id, body, &audit(&actor, INPUT_WRITE, "input", id))
        .await?;
    log_mutation(&actor, INPUT_WRITE, "create", "input", id);
    Ok(success(
        actor.request_id,
        StatusCode::CREATED,
        json!({"input":input_response(&input),"token":token.unwrap_or_default()}),
    ))
}

async fn update_input(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
    body: Result<Json<InputUpdate>, JsonRejection>,
) -> Result<Response, ApiError> {
    let Json(body) = body.map_err(ApiError::json)?;
    let (input, token) = state
        .repository
        .update_input(id, body, &audit(&actor, INPUT_WRITE, "input", id))
        .await?;
    log_mutation(&actor, INPUT_WRITE, "update", "input", id);
    Ok(success(
        actor.request_id,
        StatusCode::OK,
        json!({"input":input_response(&input),"token":token.unwrap_or_default()}),
    ))
}

async fn delete_input(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
) -> Result<StatusCode, ApiError> {
    state
        .repository
        .delete_input(id, &audit(&actor, INPUT_WRITE, "input", id))
        .await?;
    log_mutation(&actor, INPUT_WRITE, "delete", "input", id);
    Ok(StatusCode::NO_CONTENT)
}

async fn input_counts(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    RawQuery(query): RawQuery,
) -> Result<Response, ApiError> {
    let ids = url::form_urlencoded::parse(query.as_deref().unwrap_or_default().as_bytes())
        .take(101)
        .map(|(key, value)| {
            if key != "id" {
                return Err(ApiError::Invalid);
            }
            Uuid::parse_str(&value).map_err(|_| ApiError::Invalid)
        })
        .collect::<Result<Vec<_>, _>>()?;
    if ids.len() > 100 {
        return Err(ApiError::Invalid);
    }
    let counts: serde_json::Map<_, _> = state
        .repository
        .input_counts(&ids)
        .await?
        .into_iter()
        .map(|(id, count)| (id.to_string(), json!(count)))
        .collect();
    Ok(success(actor.request_id, StatusCode::OK, counts))
}
