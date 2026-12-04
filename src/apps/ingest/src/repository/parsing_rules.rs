//! 解析规则存储、预装模板和编辑版本控制。

use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sqlx::{FromRow, types::Json};

use crate::parsing_rules::RuleDefinition;
use uuid::Uuid;

use super::{Repository, RepositoryError, queue_audit};

/// 已由管理入口验证、准备持久化的规则内容。
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct NewRule {
    /// 供管理列表搜索的规则名称。
    pub name: String,
    /// 数据源厂商名称。
    pub vendor_name: String,
    /// 数据源产品名称。
    pub product_name: String,
    /// 供管理员识别规则用途的描述。
    pub description: Option<String>,
    /// 完整版本化执行定义。
    pub definition: RuleDefinition,
    /// 按录入顺序保存的原始日志。
    pub samples: Vec<String>,
}

/// 完整规则及其元信息。
#[derive(Debug, PartialEq, Serialize)]
pub struct Rule {
    /// 平台分配的稳定规则 UUID。
    pub id: Uuid,
    /// 规则显示名。
    pub name: String,
    /// 日志厂商名称。
    pub vendor_name: String,
    /// 日志产品名称。
    pub product_name: String,
    /// 规则用途。
    pub description: Option<String>,
    /// 随内容修改递增的乐观锁版本。
    pub version: i64,
    /// 是否为平台提供的可复制规则。
    pub builtin: bool,
    /// 内置规则允许绑定的协议，空值时不限制。
    pub input_protocol: Option<String>,
    /// 规则创建时间，UTC。
    pub created_at: DateTime<Utc>,
    /// 最后一次修改时间，UTC。
    pub updated_at: DateTime<Utc>,
    /// 完整版本化执行定义。
    pub definition: Json<RuleDefinition>,
    /// 用于复现规则行为的原始日志。
    pub samples: Vec<String>,
}

/// 可分页返回的规则基本信息。
#[derive(Debug, FromRow, PartialEq, Serialize)]
pub struct RuleSummary {
    /// 平台分配的稳定规则 UUID。
    pub id: Uuid,
    /// 规则显示名。
    pub name: String,
    /// 日志厂商名称。
    pub vendor_name: String,
    /// 日志产品名称。
    pub product_name: String,
    /// 规则用途。
    pub description: Option<String>,
    /// 随内容修改递增的乐观锁版本。
    pub version: i64,
    /// 是否为平台提供的可复制规则。
    pub builtin: bool,
    /// 内置规则允许绑定的协议，空值时不限制。
    pub input_protocol: Option<String>,
    /// 规则创建时间，UTC。
    pub created_at: DateTime<Utc>,
    /// 最后一次修改时间，UTC。
    pub updated_at: DateTime<Utc>,
    /// 规则声明的输出事件类，按工作台顺序。
    pub event_class_uids: Vec<i64>,
}

impl Repository {
    /// 只读核对已安装的 schema 能否接受 Rust 迁移。
    pub async fn check_migration_base(&self) -> Result<(), RepositoryError> {
        let legacy: bool = sqlx::query_scalar(
            "SELECT to_regnamespace('ingest') IS NOT NULL
                AND to_regclass('public.spx_ingest_migrations') IS NULL",
        )
        .fetch_one(&self.pool)
        .await?;
        if legacy {
            return Err(RepositoryError::LegacySchema);
        }
        Ok(())
    }

    /// 核对切换基线、执行迁移并同步内置规则。
    pub async fn migrate(&self) -> Result<(), RepositoryError> {
        self.check_migration_base().await?;
        let mut migrator = sqlx::migrate!("./migrations/pg");
        // This identifier is fixed for Ingest and never takes user input.
        migrator.dangerous_set_table_name("public.spx_ingest_migrations");
        migrator.run(&self.pool).await?;
        let mut tx = self.pool.begin().await?;
        for rule in crate::parsing_rules::builtin::RULES {
            let samples: Vec<_> = rule
                .samples
                .iter()
                .map(|sample| (*sample).to_owned())
                .collect();
            let definition = serde_json::to_value(rule.definition())
                .expect("built-in definition is serializable");
            sqlx::query_file!(
                "sql/queries/parsing_rules/install_builtin.sql",
                rule.id,
                rule.name,
                rule.vendor_name,
                rule.product_name,
                rule.description,
                definition,
                &samples,
                rule.protocol,
            )
            .execute(&mut *tx)
            .await?;
        }
        tx.commit().await?;
        Ok(())
    }
}

impl Repository {
    /// 按分页及过滤条件读取规则摘要。
    pub async fn list_rules(
        &self,
        search: &str,
        limit: u16,
        offset: u32,
        templates: bool,
        ids: &[Uuid],
    ) -> Result<Vec<RuleSummary>, RepositoryError> {
        Ok(sqlx::query_file_as!(
            RuleSummary,
            "sql/queries/parsing_rules/list_rules.sql",
            search.trim(),
            i64::from(limit.clamp(1, 100)),
            i64::from(offset),
            templates,
            ids,
        )
        .fetch_all(&self.pool)
        .await?)
    }

    /// 返回规则详情，标识不存在时返回 None。
    pub async fn get_rule(&self, id: Uuid) -> Result<Option<Rule>, RepositoryError> {
        Ok(
            sqlx::query_file_as!(Rule, "sql/queries/parsing_rules/get_rule.sql", id)
                .fetch_optional(&self.pool)
                .await?,
        )
    }

    /// 对规则元数据使用与列表相同的过滤条件计数。
    pub async fn rule_count(
        &self,
        search: &str,
        templates: bool,
        ids: &[Uuid],
    ) -> Result<i64, RepositoryError> {
        Ok(sqlx::query_file_scalar!(
            "sql/queries/parsing_rules/count_rules.sql",
            search.trim(),
            templates,
            ids,
        )
        .fetch_one(&self.pool)
        .await?)
    }

    /// 在同一个事务内创建规则与审计记录。
    pub async fn create_rule(
        &self,
        id: Uuid,
        form: &NewRule,
        audit: &Value,
    ) -> Result<Rule, RepositoryError> {
        let mut tx = self.pool.begin().await?;
        let rule = sqlx::query_file_as!(
            Rule,
            "sql/queries/parsing_rules/create_rule.sql",
            id,
            form.name.trim(),
            form.vendor_name.trim(),
            form.product_name.trim(),
            form.description
                .as_deref()
                .map(str::trim)
                .filter(|value| !value.is_empty()),
            serde_json::to_value(&form.definition).expect("rule definition is serializable"),
            &form.samples,
        )
        .fetch_one(&mut *tx)
        .await?;
        queue_audit(&mut tx, audit).await?;
        tx.commit().await?;
        Ok(rule)
    }

    /// 按期望版本更新规则并写入审计记录。
    pub async fn update_rule(
        &self,
        id: Uuid,
        version: i64,
        form: &NewRule,
        audit: &Value,
    ) -> Result<Rule, RepositoryError> {
        let mut tx = self.pool.begin().await?;
        let rule = sqlx::query_file_as!(
            Rule,
            "sql/queries/parsing_rules/update_rule.sql",
            id,
            version,
            form.name.trim(),
            form.vendor_name.trim(),
            form.product_name.trim(),
            form.description
                .as_deref()
                .map(str::trim)
                .filter(|value| !value.is_empty()),
            serde_json::to_value(&form.definition).expect("rule definition is serializable"),
            &form.samples,
        )
        .fetch_optional(&mut *tx)
        .await?
        .ok_or(RepositoryError::Conflict)?;
        queue_audit(&mut tx, audit).await?;
        tx.commit().await?;
        Ok(rule)
    }

    /// 删除未绑定且允许修改的规则，附同事务审计。
    pub async fn delete_rule(
        &self,
        id: Uuid,
        version: i64,
        audit: &Value,
    ) -> Result<(), RepositoryError> {
        let mut tx = self.pool.begin().await?;
        let result = sqlx::query!(
            "DELETE FROM ingest.parsing_rules WHERE id = $1 AND version = $2 AND NOT builtin",
            id,
            version
        )
        .execute(&mut *tx)
        .await?;
        if result.rows_affected() == 0 {
            return Err(RepositoryError::Conflict);
        }
        queue_audit(&mut tx, audit).await?;
        tx.commit().await?;
        Ok(())
    }
}
