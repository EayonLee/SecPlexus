//! 数据源持久化，含规则绑定、接入启停和令牌代次的事务约束。

use serde_json::Value;
use sqlx::{Postgres, Transaction, types::Json};

use crate::parsing_rules::RuleDefinition;
use uuid::Uuid;

use crate::inputs::{
    ActiveInput, InputCreate, InputRecord, InputUpdate, configuration, digest_token, issue_token,
};

use super::{Repository, RepositoryError, queue_audit};

pub(crate) struct InputFilter<'a> {
    pub search: &'a str,
    pub rule: Option<Uuid>,
    pub protocol: Option<&'a str>,
    pub enabled: Option<bool>,
    pub name: Option<&'a str>,
    pub port: Option<u16>,
    pub limit: u16,
    pub offset: u32,
}

impl Repository {
    pub(crate) async fn active_http_input(
        &self,
        id: Uuid,
    ) -> Result<Option<ActiveInput>, RepositoryError> {
        Ok(
            sqlx::query_file_as!(ActiveInput, "sql/queries/inputs/active_http_input.sql", id)
                .fetch_optional(&self.pool)
                .await?,
        )
    }

    pub(crate) async fn active_socket_inputs(&self) -> Result<Vec<ActiveInput>, RepositoryError> {
        Ok(
            sqlx::query_file_as!(ActiveInput, "sql/queries/inputs/active_socket_inputs.sql")
                .fetch_all(&self.pool)
                .await?,
        )
    }

    pub(crate) async fn get_input(&self, id: Uuid) -> Result<InputRecord, RepositoryError> {
        sqlx::query_file_as!(InputRecord, "sql/queries/inputs/get_input.sql", id)
            .fetch_optional(&self.pool)
            .await?
            .ok_or(RepositoryError::NotFound)
    }

    pub(crate) async fn list_inputs(
        &self,
        filter: InputFilter<'_>,
    ) -> Result<(Vec<InputRecord>, i64), RepositoryError> {
        let port = filter.port.map(|port| port.to_string());
        let items = sqlx::query_file_as!(
            InputRecord,
            "sql/queries/inputs/list_inputs.sql",
            filter.search,
            filter.rule,
            filter.protocol,
            filter.enabled,
            filter.name,
            port.as_deref(),
            i64::from(filter.limit),
            i64::from(filter.offset),
        )
        .fetch_all(&self.pool)
        .await?;
        let count = sqlx::query_file_scalar!(
            "sql/queries/inputs/count_inputs.sql",
            filter.search,
            filter.rule,
            filter.protocol,
            filter.enabled,
            filter.name,
            port.as_deref(),
        )
        .fetch_one(&self.pool)
        .await?;
        Ok((items, count))
    }

    pub(crate) async fn input_counts(
        &self,
        ids: &[Uuid],
    ) -> Result<Vec<(Uuid, i64)>, RepositoryError> {
        Ok(
            sqlx::query_file!("sql/queries/inputs/count_by_rule.sql", ids)
                .fetch_all(&self.pool)
                .await?
                .into_iter()
                .map(|row| (row.rule_id, row.count))
                .collect(),
        )
    }

    pub(crate) async fn create_input(
        &self,
        id: Uuid,
        body: InputCreate,
        audit: &Value,
    ) -> Result<(InputRecord, Option<String>), RepositoryError> {
        validate_input_name(&body.name)?;
        let (mut configuration, token) = configuration(&body)?;
        apply_retention(&mut configuration, body.raw_retention)?;
        let protocol = body.protocol.name();
        let mut tx = self.pool.begin().await?;
        check_binding(
            &mut tx,
            body.parsing_rule_id,
            body.expected_parsing_rule_version,
            protocol,
        )
        .await?;
        let input = sqlx::query_file_as!(
            InputRecord,
            "sql/queries/inputs/create_input.sql",
            id,
            body.name.trim(),
            protocol,
            body.parsing_rule_id,
            configuration,
            body.parsing_rule_id.is_some(),
        )
        .fetch_one(&mut *tx)
        .await?;
        queue_audit(&mut tx, audit).await?;
        tx.commit().await?;
        Ok((input, token))
    }

    pub(crate) async fn update_input(
        &self,
        id: Uuid,
        body: InputUpdate,
        audit: &Value,
    ) -> Result<(InputRecord, Option<String>), RepositoryError> {
        let mut tx = self.pool.begin().await?;
        let input: InputRecord =
            sqlx::query_file_as!(InputRecord, "sql/queries/inputs/lock_input.sql", id)
                .fetch_optional(&mut *tx)
                .await?
                .ok_or(RepositoryError::NotFound)?;
        let name = body.name.as_deref().unwrap_or(&input.name);
        validate_input_name(name)?;
        if body.unbind_parsing_rule && body.parsing_rule_id.is_some() {
            return Err(RepositoryError::InvalidInput);
        }
        check_binding(
            &mut tx,
            body.parsing_rule_id,
            body.expected_parsing_rule_version,
            &input.protocol,
        )
        .await?;
        let rule = if body.unbind_parsing_rule {
            None
        } else {
            body.parsing_rule_id.or(input.parsing_rule_id)
        };
        let enabled = body.enabled.unwrap_or(input.enabled && rule.is_some());
        if enabled && rule.is_none() || body.rotate_token && input.protocol != "http" {
            return Err(RepositoryError::InvalidInput);
        }
        let token = body.rotate_token.then(issue_token);
        let mut configuration = input.configuration;
        apply_retention(&mut configuration, body.raw_retention)?;
        if let Some(token) = &token {
            configuration["token_sha256"] = serde_json::json!(digest_token(token));
        }
        let input = sqlx::query_file_as!(
            InputRecord,
            "sql/queries/inputs/update_input.sql",
            id,
            name.trim(),
            rule,
            configuration,
            enabled,
            i64::from(token.is_some()),
        )
        .fetch_one(&mut *tx)
        .await?;
        queue_audit(&mut tx, audit).await?;
        tx.commit().await?;
        Ok((input, token))
    }

    pub(crate) async fn delete_input(
        &self,
        id: Uuid,
        audit: &Value,
    ) -> Result<(), RepositoryError> {
        let mut tx = self.pool.begin().await?;
        if sqlx::query!("DELETE FROM ingest.inputs WHERE id = $1", id)
            .execute(&mut *tx)
            .await?
            .rows_affected()
            == 0
        {
            return Err(RepositoryError::NotFound);
        }
        queue_audit(&mut tx, audit).await?;
        tx.commit().await?;
        Ok(())
    }
}

fn apply_retention(
    configuration: &mut Value,
    retention: Option<crate::inputs::RawRetention>,
) -> Result<(), RepositoryError> {
    if let Some(retention) = retention {
        if !retention.valid() {
            return Err(RepositoryError::InvalidInput);
        }
        configuration["raw_retention"] = serde_json::json!(retention);
    }
    Ok(())
}

fn validate_input_name(name: &str) -> Result<(), RepositoryError> {
    if (1..=100).contains(&name.trim().chars().count()) && !name.contains(char::from(0)) {
        Ok(())
    } else {
        Err(RepositoryError::InvalidInput)
    }
}

async fn check_binding(
    tx: &mut Transaction<'_, Postgres>,
    id: Option<Uuid>,
    version: Option<i64>,
    protocol: &str,
) -> Result<(), RepositoryError> {
    if let Some(id) = id {
        let bound = sqlx::query_file_scalar!(
            "sql/queries/inputs/lock_rule_version_for_binding.sql",
            id,
            protocol,
        )
        .fetch_optional(&mut **tx)
        .await?;
        if bound.is_none() || bound != version {
            return Err(RepositoryError::Conflict);
        }
    } else if version.is_some() {
        return Err(RepositoryError::InvalidInput);
    }
    Ok(())
}
