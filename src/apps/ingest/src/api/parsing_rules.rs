//! 解析规则管理、阶段化样例预览和保存时复核。

use axum::{
    Extension, Json,
    extract::{Path, Query, State, rejection::JsonRejection},
    http::StatusCode,
    response::Response,
};
use serde::Deserialize;
use serde_json::{Value, json};
use uuid::Uuid;

use axum::{
    Router, middleware,
    routing::{get, post},
};
use spx_http::axum::success;
use spx_iam_client::Iam;

use super::{
    StateData,
    auth::{Actor, RULE_WRITE, audit, log_mutation},
    default_page_size,
    response::ApiError,
};
use crate::{
    parsing_rules::preview::{EventPreviewInput, PreviewInput, PreviewResult, evaluate},
    repository::NewRule,
};

pub(super) fn routes(iam: Iam) -> Router<StateData> {
    Router::new()
        .route("/parsing-rules", get(list_rules).post(create_rule))
        .route(
            "/parsing-rules/{id}",
            get(get_rule).patch(update_rule).delete(delete_rule),
        )
        .route("/parsing-rules/preview", post(preview))
        .route("/parsing-rules/{id}/preview", get(stored_preview))
        .route_layer(middleware::from_fn_with_state(
            iam,
            super::auth::authorize_rule,
        ))
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct RuleList {
    ids: Option<String>,
    #[serde(default)]
    template: bool,
    #[serde(default)]
    q: String,
    #[serde(default = "default_page_size")]
    limit: u16,
    #[serde(default)]
    offset: u32,
}

async fn list_rules(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Query(query): Query<RuleList>,
) -> Result<Response, ApiError> {
    if query.q.len() > 512 || !(1..=100).contains(&query.limit) || query.offset > 100_000 {
        return Err(ApiError::Invalid);
    }
    let ids = query
        .ids
        .as_deref()
        .map(|value| {
            value
                .split(',')
                .take(101)
                .map(Uuid::parse_str)
                .collect::<Result<Vec<_>, _>>()
        })
        .transpose()
        .map_err(|_| ApiError::Invalid)?
        .unwrap_or_default();
    if ids.len() > 100 {
        return Err(ApiError::Invalid);
    }
    let items = state
        .repository
        .list_rules(&query.q, query.limit, query.offset, query.template, &ids)
        .await?;
    let total = state
        .repository
        .rule_count(&query.q, query.template, &ids)
        .await?;
    Ok(success(
        actor.request_id,
        StatusCode::OK,
        json!({"items":items,"limit":query.limit,"offset":query.offset,"total":total}),
    ))
}

async fn get_rule(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
) -> Result<Response, ApiError> {
    let rule = state
        .repository
        .get_rule(id)
        .await?
        .ok_or(ApiError::NotFound)?;
    Ok(success(actor.request_id, StatusCode::OK, rule))
}

async fn create_rule(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    body: Result<Json<NewRule>, JsonRejection>,
) -> Result<Response, ApiError> {
    let Json(input) = body.map_err(ApiError::json)?;
    save_validation(&state, &input).await?;
    let id = Uuid::new_v4();
    let rule = state
        .repository
        .create_rule(id, &input, &audit(&actor, RULE_WRITE, "parsing_rule", id))
        .await?;
    log_mutation(&actor, RULE_WRITE, "create", "parsing_rule", id);
    Ok(success(actor.request_id, StatusCode::CREATED, rule))
}

async fn update_rule(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
    Query(query): Query<Revision>,
    body: Result<Json<NewRule>, JsonRejection>,
) -> Result<Response, ApiError> {
    let Json(input) = body.map_err(ApiError::json)?;
    if query.version <= 0 {
        return Err(ApiError::Invalid);
    }
    save_validation(&state, &input).await?;
    let rule = state
        .repository
        .update_rule(
            id,
            query.version,
            &input,
            &audit(&actor, RULE_WRITE, "parsing_rule", id),
        )
        .await?;
    log_mutation(&actor, RULE_WRITE, "update", "parsing_rule", id);
    Ok(success(actor.request_id, StatusCode::OK, rule))
}

#[derive(Deserialize)]
struct Revision {
    version: i64,
}

async fn delete_rule(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
    Query(query): Query<Revision>,
) -> Result<StatusCode, ApiError> {
    if query.version <= 0 {
        return Err(ApiError::Invalid);
    }
    state
        .repository
        .delete_rule(
            id,
            query.version,
            &audit(&actor, RULE_WRITE, "parsing_rule", id),
        )
        .await?;
    log_mutation(&actor, RULE_WRITE, "delete", "parsing_rule", id);
    Ok(StatusCode::NO_CONTENT)
}

impl PreviewResult {
    pub(super) fn field_errors(&self) -> Vec<spx_http::FieldError> {
        let field = self.invalid_field.clone().or_else(|| {
            (!self.compile_diagnostics.is_empty()).then(|| "definition.parser.source".into())
        });
        if let Some(field) = field {
            return vec![spx_http::FieldError {
                field,
                code: "invalid_value".into(),
                limit: None,
                actual: None,
            }];
        }
        self.samples
            .iter()
            .enumerate()
            .filter(|(_, sample)| !sample.diagnostics.is_empty())
            .take(32)
            .map(|(index, _)| spx_http::FieldError {
                field: format!("samples.{index}"),
                code: "invalid_value".into(),
                limit: None,
                actual: None,
            })
            .collect()
    }
}

async fn preview(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    body: Result<Json<PreviewInput>, JsonRejection>,
) -> Result<Response, ApiError> {
    let Json(input) = body.map_err(ApiError::json)?;
    let result = evaluate(input, &state.catalog, state.limits, &state.preview_slots).await?;
    Ok(success(actor.request_id, StatusCode::OK, result))
}

async fn stored_preview(
    State(state): State<StateData>,
    Extension(actor): Extension<Actor>,
    Path(id): Path<Uuid>,
    Query(query): Query<Revision>,
) -> Result<Response, ApiError> {
    let rule = state
        .repository
        .get_rule(id)
        .await?
        .ok_or(ApiError::NotFound)?;
    if query.version != rule.version {
        return Err(ApiError::Conflict);
    }
    let result = evaluate(
        PreviewInput::Events(EventPreviewInput {
            definition: rule.definition.0,
            samples: rule.samples,
            name: rule.name,
            vendor_name: rule.vendor_name,
            product_name: rule.product_name,
            provenance: Some((rule.id, rule.version)),
        }),
        &state.catalog,
        state.limits,
        &state.preview_slots,
    )
    .await?;
    Ok(success(actor.request_id, StatusCode::OK, result))
}

fn validate_write(input: &NewRule) -> Result<(), ApiError> {
    if !(1..=100).contains(&input.name.trim().chars().count())
        || !(1..=120).contains(&input.vendor_name.trim().chars().count())
        || !(1..=120).contains(&input.product_name.trim().chars().count())
        || input.description.as_deref().is_some_and(|value| {
            value.trim().chars().count() > 1000 || value.contains(char::from(0))
        })
        || [&input.name, &input.vendor_name, &input.product_name]
            .iter()
            .any(|value| value.contains(char::from(0)))
    {
        return Err(ApiError::Invalid);
    }
    // PostgreSQL text[] 和 jsonb 均无法储存 U+0000。只校验管理写入，在线原始记录可以含任意字节。
    let invalid_field = input
        .samples
        .iter()
        .position(|sample| sample.contains('\0'))
        .map(|index| format!("samples.{index}"))
        .or_else(|| {
            let definition =
                serde_json::to_value(&input.definition).expect("rule definition is serializable");
            invalid_storage_path(&definition, "definition".into())
        });
    if invalid_field.is_some() {
        return Err(ApiError::PreviewFailed(PreviewResult {
            invalid_field,
            ..PreviewResult::default()
        }));
    }
    Ok(())
}

fn invalid_storage_path(value: &Value, path: String) -> Option<String> {
    match value {
        Value::String(text) => text.contains('\0').then_some(path),
        Value::Array(items) => items
            .iter()
            .enumerate()
            .find_map(|(index, item)| invalid_storage_path(item, format!("{path}.{index}"))),
        Value::Object(fields) => fields
            .iter()
            .find_map(|(name, value)| invalid_storage_path(value, format!("{path}.{name}"))),
        _ => None,
    }
}

async fn save_validation(state: &StateData, input: &NewRule) -> Result<(), ApiError> {
    validate_write(input)?;
    let result = evaluate(
        PreviewInput::Events(EventPreviewInput {
            definition: input.definition.clone(),
            samples: input.samples.clone(),
            name: input.name.clone(),
            vendor_name: input.vendor_name.clone(),
            product_name: input.product_name.clone(),
            provenance: None,
        }),
        &state.catalog,
        state.limits,
        &state.preview_slots,
    )
    .await?;
    if !result.verified {
        return Err(ApiError::PreviewFailed(result));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rejects_text_that_postgresql_cannot_persist_before_saving_a_rule() {
        let mut body = json!({
            "name": "Example",
            "vendor_name": "Example",
            "product_name": "Gateway",
            "definition": {
                "parser": {"type": "vrl", "source": ". = {\"fields\": {}}"},
                "event_contract_version": "v1",
                "output_mappings": []
            },
            "samples": [r#"{"example":"\u0000"}"#]
        });
        let escaped: NewRule = serde_json::from_value(body.clone()).unwrap();
        assert!(validate_write(&escaped).is_ok());

        body["samples"][0] = json!("a\0b");
        let invalid_sample = serde_json::from_value(body.clone()).unwrap();
        let Err(ApiError::PreviewFailed(result)) = validate_write(&invalid_sample) else {
            panic!("expected validation error for invalid sample text");
        };
        assert_eq!(result.field_errors()[0].field, "samples.0");

        body["samples"][0] = json!("safe");
        body["definition"]["additional_fields"] = json!([
            {"name": "value", "value": {"type": "string", "value": "a\0b"}}
        ]);
        let invalid_definition = serde_json::from_value(body).unwrap();
        let Err(ApiError::PreviewFailed(result)) = validate_write(&invalid_definition) else {
            panic!("expected validation error for an invalid literal");
        };
        assert_eq!(
            result.field_errors()[0].field,
            "definition.additional_fields.0.value.value"
        );
    }
}
