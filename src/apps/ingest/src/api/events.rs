//! 只读 OCSF 目录与标准事件回查。

use std::{collections::BTreeMap, sync::LazyLock};

use axum::{
    Extension,
    extract::{Path, Query, State},
    http::{HeaderValue, StatusCode, header},
    response::{IntoResponse, Response},
};
use chrono::{DateTime, Utc};
use serde::Deserialize;
use serde_json::{Value, json};
use uuid::Uuid;

use axum::{Router, middleware, routing::get};
use spx_http::axum::success;
use spx_iam_client::Iam;

use super::{StateData, auth::Actor, response::ApiError};
use crate::{
    inputs::retention::{RetentionStatus, SourcePosition},
    repository::event_store::StoreError,
};

pub(super) fn routes(iam: Iam) -> Router<StateData> {
    let catalog = Router::new()
        .route("/event-schema", get(event_schema))
        .route("/event-schema/fields", get(event_fields))
        .route("/event-schema/classes/{id}", get(event_class))
        .route_layer(middleware::from_fn_with_state(
            iam.clone(),
            super::auth::authorize_rule,
        ));
    let raw = Router::new()
        .route("/events/{id}/raw-data", get(read_event_raw))
        .route("/events/{id}/raw-data/download", get(download_event_raw))
        .route(
            "/inputs/{id}/source-records/{record_id}",
            get(read_input_raw),
        )
        .route(
            "/inputs/{id}/source-records/{record_id}/download",
            get(download_input_raw),
        )
        .route_layer(middleware::from_fn_with_state(
            iam.clone(),
            super::auth::authorize_raw,
        ));
    Router::new()
        .route("/events/{id}", get(read_event))
        .route_layer(middleware::from_fn_with_state(
            iam,
            super::auth::authorize_event,
        ))
        .merge(catalog)
        .merge(raw)
}

#[derive(Deserialize)]
struct EventQuery {
    from: DateTime<Utc>,
    to: DateTime<Utc>,
    format: Option<EventFormat>,
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
enum EventFormat {
    Ocsf,
}

async fn read_event(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
    Query(query): Query<EventQuery>,
) -> Result<Response, ApiError> {
    let export = matches!(query.format, Some(EventFormat::Ocsf));
    let document = load_event(&state, actor.request_id, id, query).await?;
    if export {
        let event = state
            .catalog
            .export_ocsf(document)
            .map_err(|_| ApiError::Unavailable)?;
        return Ok((
            [
                (header::CACHE_CONTROL, HeaderValue::from_static("no-store")),
                (
                    header::CONTENT_DISPOSITION,
                    HeaderValue::from_static("attachment; filename=event.json"),
                ),
            ],
            axum::Json(event),
        )
            .into_response());
    }
    Ok(success(actor.request_id, StatusCode::OK, document))
}

async fn load_event(
    state: &StateData,
    request_id: Uuid,
    id: Uuid,
    query: EventQuery,
) -> Result<Value, ApiError> {
    if id.is_nil() || query.from >= query.to || query.to - query.from > chrono::TimeDelta::days(31)
    {
        return Err(ApiError::Invalid);
    }
    let aligned_start = |time: DateTime<Utc>| {
        time.timestamp_millis()
            + i64::from(!time.timestamp_subsec_nanos().is_multiple_of(1_000_000))
    };
    state
        .store
        .read(id, aligned_start(query.from), aligned_start(query.to))
        .await
        .map_err(|error| log_store_failure(request_id, "event", error))?
        .ok_or(ApiError::NotFound)
}

// StoreError 的显示值仅包含受控分类，不输出驱动上下文、查询及参数。
fn log_store_failure(request_id: Uuid, resource: &str, error: StoreError) -> ApiError {
    tracing::error!(event = "ingest.storage.read_failed", %request_id, resource, %error, "Could not read from ClickHouse");
    ApiError::Unavailable
}

async fn event_raw(
    state: &StateData,
    actor: Actor,
    id: Uuid,
    query: EventQuery,
    download: bool,
) -> Result<Response, ApiError> {
    let event = load_event(state, actor.request_id, id, query).await?;
    let source = &event["metadata"]["spx"];
    let status = source["raw_data_status"].as_str().unwrap_or("disabled");
    let expires_at = source["raw_data_expires_at"].as_i64();
    let mut bytes = None;
    let status = match (status, expires_at) {
        ("queued", Some(expiry)) if expiry <= Utc::now().timestamp_millis() => "expired",
        ("queued", Some(expiry)) => {
            let uuid = |key: &str| {
                source[key]
                    .as_str()
                    .and_then(|value| Uuid::parse_str(value).ok())
                    .ok_or(ApiError::Unavailable)
            };
            let received = source["received_at"]
                .as_i64()
                .filter(|time| crate::events::storable_millis(*time))
                .ok_or(ApiError::Unavailable)?;
            let position = source["raw_data_partition"]
                .as_i64()
                .and_then(|value| i32::try_from(value).ok())
                .zip(source["raw_data_offset"].as_i64())
                .map(|(partition, offset)| SourcePosition { partition, offset });
            let input = uuid("input_id")?;
            let record = uuid("source_record_id")?;
            bytes = load_raw_bytes(state, actor.request_id, input, received, record).await?;
            if bytes.is_some() {
                "available"
            } else {
                let (status, recovered) = resolve_raw_gap(
                    state,
                    actor.request_id,
                    input,
                    received,
                    record,
                    Some(expiry),
                    position,
                )
                .await?;
                bytes = recovered;
                status
            }
        }
        ("size_exceeded", _) => "size_exceeded",
        ("disabled", _) => "disabled",
        _ => return Err(ApiError::Unavailable),
    };
    raw_response(actor, bytes, status, expires_at, download)
}

async fn read_event_raw(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
    Query(query): Query<EventQuery>,
) -> Result<Response, ApiError> {
    event_raw(&state, actor, id, query, false).await
}

async fn download_event_raw(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
    Query(query): Query<EventQuery>,
) -> Result<Response, ApiError> {
    event_raw(&state, actor, id, query, true).await
}

#[derive(Deserialize)]
struct SourceQuery {
    received_at: i64,
}

async fn input_raw(
    state: &StateData,
    actor: Actor,
    input_id: Uuid,
    record_id: Uuid,
    query: SourceQuery,
    download: bool,
) -> Result<Response, ApiError> {
    if input_id.is_nil() || record_id.is_nil() || !crate::events::storable_millis(query.received_at)
    {
        return Err(ApiError::Invalid);
    }
    if let Some(source) = state
        .store
        .read_source(input_id, query.received_at, record_id)
        .await
        .map_err(|error| log_store_failure(actor.request_id, "source_record", error))?
    {
        return raw_response(
            actor,
            Some(source.bytes),
            "available",
            Some(source.expires_at),
            download,
        );
    }
    let diagnostic = state
        .observation
        .recent_diagnostics(input_id)
        .await
        .ok_or_else(|| {
            tracing::error!(event = "ingest.observation.read_failed", request_id = %actor.request_id, "Could not read recent diagnostics");
            ApiError::Unavailable
        })?
        .into_iter()
        .find(|entry| entry.source_record_id == record_id && entry.received_at == query.received_at)
        .ok_or(ApiError::NotFound)?;
    let (status, bytes) = match diagnostic.raw_data_status {
        RetentionStatus::Disabled => ("disabled", None),
        RetentionStatus::SizeExceeded => ("size_exceeded", None),
        RetentionStatus::Queued => {
            resolve_raw_gap(
                state,
                actor.request_id,
                input_id,
                query.received_at,
                record_id,
                diagnostic.raw_data_expires_at,
                diagnostic.raw_data_position,
            )
            .await?
        }
    };
    raw_response(
        actor,
        bytes,
        status,
        diagnostic.raw_data_expires_at,
        download,
    )
}

async fn load_raw_bytes(
    state: &StateData,
    request_id: Uuid,
    input: Uuid,
    received_at: i64,
    record: Uuid,
) -> Result<Option<Vec<u8>>, ApiError> {
    Ok(state
        .store
        .read_source(input, received_at, record)
        .await
        .map_err(|error| log_store_failure(request_id, "source_record", error))?
        .map(|source| source.bytes))
}

async fn resolve_raw_gap(
    state: &StateData,
    request_id: Uuid,
    input: Uuid,
    received_at: i64,
    record: Uuid,
    expires_at: Option<i64>,
    position: Option<SourcePosition>,
) -> Result<(&'static str, Option<Vec<u8>>), ApiError> {
    let expired = || expires_at.is_some_and(|expiry| expiry <= Utc::now().timestamp_millis());
    if expired() {
        return Ok(("expired", None));
    }
    let (Some(progress), Some(position)) = (&state.source_archive, position) else {
        return Ok(("unavailable", None));
    };
    let passed = progress.passed(position).await.map_err(|error| {
        tracing::warn!(event = "ingest.archive.progress_failed", %request_id,
            code = ?error.rdkafka_error_code(), "Could not read source archive progress");
        ApiError::Unavailable
    })?;
    if !passed {
        return Ok((if expired() { "expired" } else { "pending" }, None));
    }
    // The archive may have inserted the row after the first read but before committing.
    let bytes = load_raw_bytes(state, request_id, input, received_at, record).await?;
    let status = if bytes.is_some() {
        "available"
    } else if expired() {
        "expired"
    } else {
        "unavailable"
    };
    Ok((status, bytes))
}

async fn read_input_raw(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path((input_id, record_id)): Path<(Uuid, Uuid)>,
    Query(query): Query<SourceQuery>,
) -> Result<Response, ApiError> {
    input_raw(&state, actor, input_id, record_id, query, false).await
}

async fn download_input_raw(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path((input_id, record_id)): Path<(Uuid, Uuid)>,
    Query(query): Query<SourceQuery>,
) -> Result<Response, ApiError> {
    input_raw(&state, actor, input_id, record_id, query, true).await
}

fn raw_response(
    actor: Actor,
    bytes: Option<Vec<u8>>,
    status: &str,
    expires_at: Option<i64>,
    download: bool,
) -> Result<Response, ApiError> {
    let response = if download {
        let bytes = bytes.ok_or(ApiError::NotFound)?;
        (
            [
                (header::CACHE_CONTROL, HeaderValue::from_static("no-store")),
                (
                    header::CONTENT_TYPE,
                    HeaderValue::from_static("application/octet-stream"),
                ),
                (
                    header::CONTENT_DISPOSITION,
                    HeaderValue::from_static("attachment; filename=raw-data.bin"),
                ),
            ],
            bytes,
        )
            .into_response()
    } else {
        let size_bytes = bytes.as_ref().map(Vec::len);
        let raw_data = bytes.and_then(|bytes| String::from_utf8(bytes).ok());
        let status = if status == "available" && raw_data.is_none() {
            "binary"
        } else {
            status
        };
        success(
            actor.request_id,
            StatusCode::OK,
            json!({
                "status": status, "raw_data": raw_data, "size_bytes": size_bytes, "expires_at": expires_at
            }),
        )
    };
    Ok(response)
}

#[derive(Deserialize)]
struct SchemaQuery {
    contract_version: Option<String>,
}

fn schema(query: SchemaQuery) -> Result<&'static Value, ApiError> {
    // The catalog is embedded for this binary and cannot change between requests.
    static CATALOG: LazyLock<Result<Value, serde_json::Error>> =
        LazyLock::new(|| serde_json::from_str(include_str!("../../schema/events/catalog.json")));
    let catalog = CATALOG.as_ref().map_err(|_| ApiError::Unavailable)?;
    if query.contract_version.as_deref().is_some_and(|version| {
        !version.is_empty() && Some(version) != catalog["contract_version"].as_str()
    }) {
        return Err(ApiError::NotFound);
    }
    Ok(catalog)
}

async fn event_schema(
    Extension(actor): Extension<Actor>,
    Query(query): Query<SchemaQuery>,
) -> Result<Response, ApiError> {
    let catalog = schema(query)?;
    let classes: Vec<_> = catalog["classes"]
        .as_array()
        .into_iter()
        .flatten()
        .cloned()
        .map(|mut class| {
            if let Some(fields) = class.as_object_mut() {
                fields.remove("fields");
            }
            class
        })
        .collect();
    Ok(success(
        actor.request_id,
        StatusCode::OK,
        json!({"contract_version":catalog["contract_version"],"ocsf_version":catalog["ocsf_version"],"catalog_revision":catalog["catalog_revision"],"classes":classes}),
    ))
}

async fn event_fields(
    Extension(actor): Extension<Actor>,
    Query(query): Query<SchemaQuery>,
) -> Result<Response, ApiError> {
    let catalog = schema(query)?;
    // 目录随二进制发布。按路径聚合一次，各事件类的约束随 usage 保留。
    static FIELDS: LazyLock<Result<Value, ApiError>> = LazyLock::new(|| {
        let catalog = schema(SchemaQuery {
            contract_version: None,
        })?;
        let mut by_path = BTreeMap::<&str, (Value, Vec<Value>)>::new();
        for class in catalog["classes"].as_array().ok_or(ApiError::Unavailable)? {
            for field in class["fields"].as_array().ok_or(ApiError::Unavailable)? {
                let path = field["path"].as_str().ok_or(ApiError::Unavailable)?;
                let entry = by_path
                    .entry(path)
                    .or_insert_with(|| (field.clone(), Vec::new()));
                entry
                    .1
                    .push(json!({"class_uid":class["class_uid"], "field":field}));
            }
        }
        let fields: Vec<_> = by_path
            .into_values()
            .map(|(mut field, usages)| {
                field["usages"] = json!(usages);
                field
            })
            .collect();
        Ok(json!(fields))
    });
    let fields = FIELDS.as_ref().map_err(|_| ApiError::Unavailable)?;
    Ok(success(
        actor.request_id,
        StatusCode::OK,
        json!({"contract_version":catalog["contract_version"],"ocsf_version":catalog["ocsf_version"],"catalog_revision":catalog["catalog_revision"],"fields":fields}),
    ))
}

async fn event_class(
    Extension(actor): Extension<Actor>,
    Path(id): Path<i64>,
    Query(query): Query<SchemaQuery>,
) -> Result<Response, ApiError> {
    if id < 0 {
        return Err(ApiError::Invalid);
    }
    let catalog = schema(query)?;
    let class = catalog["classes"]
        .as_array()
        .and_then(|classes| classes.iter().find(|class| class["class_uid"] == id))
        .ok_or(ApiError::NotFound)?;
    let mut class = class.clone();
    for key in ["contract_version", "ocsf_version", "catalog_revision"] {
        class[key] = catalog[key].clone();
    }
    Ok(success(actor.request_id, StatusCode::OK, class))
}
