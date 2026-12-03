//! ClickHouse Event 物理结构校验、批量写入及按标识回查。

use std::{
    net::{IpAddr, Ipv6Addr},
    time::Duration,
};

use clickhouse::{Client, Row, sql::Identifier};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use thiserror::Error;
use uuid::Uuid;

use crate::events::{Catalog, storable_millis};

mod source_records;
pub use source_records::ArchivedSource;

const COLUMNS: &str = include_str!("../../migrations/clickhouse/00001_columns.json");
const TABLE: &str = include_str!("../../migrations/clickhouse/00001_events.sql.tmpl");
const LEDGER: &str = include_str!("../../migrations/clickhouse/ledger.sql");

/// Event 仓储的配置、投影和驱动错误。
#[derive(Debug, Error)]
pub enum StoreError {
    /// 数据库标识或操作超时无效。
    #[error("Invalid ClickHouse database or request timeout")]
    Configuration,
    /// 原生 ClickHouse 查询或写入错误。
    #[error("ClickHouse operation failed")]
    Query(#[from] clickhouse::error::Error),
    /// ClickHouse 未在配置时限内完成。
    #[error("ClickHouse operation timed out")]
    Timeout(#[from] tokio::time::error::Elapsed),
    /// 事件表的指定物理属性发生漂移。
    #[error("ClickHouse Event schema differs at {0}")]
    Schema(&'static str),
    /// 输入事件缺少可投影的字段。
    #[error("Invalid Event field {0}")]
    InvalidEvent(&'static str),
    /// 运行账号未获得 Event 表所需的读写权限。
    #[error("ClickHouse requires SELECT and INSERT permissions on events")]
    Permissions,
    /// 原文归档账号必须具备原文表的读写权限。
    #[error("ClickHouse requires SELECT and INSERT permissions on source_records")]
    SourcePermissions,
    /// API 账号缺少指定表的点查权限。
    #[error("ClickHouse requires SELECT permission on {0}")]
    ReadPermissions(&'static str),
}

/// ClickHouse Event 表的类型化仓储。
#[derive(Clone)]
pub struct EventStore {
    client: Client,
    database: String,
    timeout: Duration,
}

/// 由 Event 目录投影得到、待批量写入的行。
#[derive(Row, Serialize)]
pub struct ArchiveRow<'a> {
    #[serde(with = "clickhouse::serde::uuid")]
    event_id: Uuid,
    event_time: i64,
    received_at: i64,
    class_uid: u32,
    category_uid: u16,
    activity_id: u16,
    type_uid: u64,
    severity_id: u8,
    ocsf_version: String,
    contract_version: String,
    #[serde(with = "clickhouse::serde::uuid")]
    input_id: Uuid,
    vendor_name: Option<String>,
    product_name: Option<String>,
    parsing_rule_name: Option<String>,
    #[serde(with = "clickhouse::serde::uuid::option")]
    source_record_id: Option<Uuid>,
    src_ip: Option<Ipv6Addr>,
    dst_ip: Option<Ipv6Addr>,
    src_port: Option<u16>,
    dst_port: Option<u16>,
    event_json: &'a str,
    parse_outcome: &'a str,
}

#[derive(Debug, Deserialize)]
struct Definition {
    name: String,
    #[serde(rename = "type")]
    kind: String,
    comment: String,
}

#[derive(Row, Deserialize)]
struct Column {
    name: String,
    #[serde(rename = "type")]
    kind: String,
    comment: String,
    default_kind: String,
    default_expression: String,
}

#[derive(Row, Deserialize)]
struct Table {
    engine: String,
    partition_key: String,
    sorting_key: String,
    primary_key: String,
    create_table_query: String,
}

impl EventStore {
    /// 验证数据库标识并设置查询与写入时限。
    pub fn new(client: Client, database: &str, timeout: Duration) -> Result<Self, StoreError> {
        let mut chars = database.bytes();
        if timeout.is_zero()
            || database.len() > 63
            || !chars
                .next()
                .is_some_and(|byte| byte.is_ascii_alphabetic() || byte == b'_')
            || !chars.all(|byte| byte.is_ascii_alphanumeric() || byte == b'_')
        {
            return Err(StoreError::Configuration);
        }
        Ok(Self {
            client: client
                .with_database("default")
                .with_setting("wait_end_of_query", "1")
                .with_setting("async_insert", "0"),
            database: database.into(),
            timeout,
        })
    }

    /// 按 DDL 与账本安装或验证 Event 表结构。
    pub async fn migrate(&self) -> Result<(), StoreError> {
        tokio::time::timeout(self.timeout, self.apply_migration()).await?
    }

    async fn apply_migration(&self) -> Result<(), StoreError> {
        let name = Identifier(&self.database);
        self.client
            .query("CREATE DATABASE IF NOT EXISTS ?")
            .bind(name)
            .execute()
            .await?;
        let client = self.client.clone().with_database(&self.database);
        client.query(&LEDGER.replace("spx.", "")).execute().await?;
        let mut digest = Sha256::new();
        digest.update(TABLE);
        digest.update([0]);
        digest.update(COLUMNS);
        digest.update([0]);
        digest.update(source_records::DDL);
        let checksum = format!("{:x}", digest.finalize());
        let existing = client
            .query("SELECT DISTINCT checksum FROM event_schema_migrations WHERE version = 1")
            .fetch_all::<String>()
            .await?;
        if !existing.is_empty() {
            if existing.as_slice() != [checksum] {
                return Err(StoreError::Schema("migration checksum"));
            }
            return self.check_schema().await;
        }
        let ddl = render_ddl()?.replace("CREATE TABLE spx.", "CREATE TABLE IF NOT EXISTS ");
        client.query(&ddl).execute().await?;
        client.query(source_records::DDL).execute().await?;
        self.check_schema().await?;
        client
            .query("INSERT INTO event_schema_migrations (version, checksum) VALUES (1, ?)")
            .bind(checksum)
            .execute()
            .await?;
        Ok(())
    }

    /// 检查表、列、排序和分区表达式是否与部署版本一致。
    pub async fn check_schema(&self) -> Result<(), StoreError> {
        self.check_event_schema().await?;
        self.check_source_schema().await
    }

    /// 核对标准事件表，归档时不依赖原文表可用。
    pub async fn check_event_schema(&self) -> Result<(), StoreError> {
        tokio::time::timeout(self.timeout, self.compare_event_schema()).await?
    }

    async fn compare_event_schema(&self) -> Result<(), StoreError> {
        let columns = self.client.query("SELECT ?fields FROM system.columns WHERE database = ? AND table = 'events' ORDER BY position")
            .bind(&self.database).fetch_all::<Column>().await?;
        let expected = definitions()?;
        if columns.len() != expected.len() + 1 {
            return Err(StoreError::Schema("column count"));
        }
        for (actual, expected) in columns.iter().zip(expected) {
            if actual.name != expected.name
                || actual.kind != expected.kind
                || actual.comment != expected.comment
                || !actual.default_kind.is_empty()
                || !actual.default_expression.is_empty()
            {
                return Err(StoreError::Schema("column definition"));
            }
        }
        let outcome = columns.last().ok_or(StoreError::Schema("parse_outcome"))?;
        if outcome.name != "parse_outcome"
            || outcome.kind != "LowCardinality(String)"
            || outcome.comment != "解析结果：ok、partial 或 error"
            || outcome.default_kind != "DEFAULT"
            || outcome.default_expression != "'ok'"
        {
            return Err(StoreError::Schema("parse_outcome"));
        }
        let table = self
            .client
            .query("SELECT ?fields FROM system.tables WHERE database = ? AND name = 'events'")
            .bind(&self.database)
            .fetch_one::<Table>()
            .await?;
        let compact = |sql: &str| sql.split_whitespace().collect::<String>();
        let order = "class_uid,event_time,event_id";
        if table.engine != "ReplacingMergeTree"
            || compact(&table.partition_key) != "toYYYYMM(event_time)"
            || compact(&table.sorting_key) != order
            || compact(&table.primary_key) != order
        {
            return Err(StoreError::Schema("engine or key"));
        }
        if table
            .create_table_query
            .split_ascii_whitespace()
            .any(|token| token == "TTL")
            || table.create_table_query.matches(" CONSTRAINT ").count() != 1
            || !compact(&table.create_table_query)
                .replace('`', "")
                .contains(
                    "CONSTRAINTevent_parse_outcomeCHECKparse_outcomeIN('ok','partial','error')",
                )
        {
            return Err(StoreError::Schema("retention or constraints"));
        }
        Ok(())
    }

    /// 验证归档账号的 Event 表读取和写入权限。
    pub async fn check_permissions(&self) -> Result<(), StoreError> {
        let client = self.client.clone().with_database(&self.database);
        let query = client.query("CHECK GRANT SELECT, INSERT ON events");
        let granted = tokio::time::timeout(self.timeout, query.fetch_one::<u8>()).await??;
        if granted != 1 {
            return Err(StoreError::Permissions);
        }
        Ok(())
    }

    /// 验证 API 账号可以回查事件和来源原文。读取过程不要求写入权限。
    pub async fn check_read_permissions(&self) -> Result<(), StoreError> {
        let client = self.client.clone().with_database(&self.database);
        for table in ["events", "source_records"] {
            let query = client
                .query("CHECK GRANT SELECT ON ?")
                .bind(Identifier(table));
            if tokio::time::timeout(self.timeout, query.fetch_one::<u8>()).await?? != 1 {
                return Err(StoreError::ReadPermissions(table));
            }
        }
        Ok(())
    }

    /// 从标准 Event 得到 ClickHouse 行，保留标准化后的 JSON 以供回查。
    pub fn project<'a>(
        &self,
        catalog: &Catalog,
        raw: &'a str,
    ) -> Result<ArchiveRow<'a>, StoreError> {
        let event: Value =
            serde_json::from_str(raw).map_err(|_| StoreError::InvalidEvent("event_json"))?;
        // 原文只允许从独立留存表通过额外授权读取，普通事件表不接受此字段。
        if event.get("raw_data").is_some() {
            return Err(StoreError::InvalidEvent("raw_data"));
        }
        if !catalog.validates_archive_event(&event) {
            return Err(StoreError::InvalidEvent("event_contract"));
        }
        let metadata = &event["metadata"];
        let spx = &metadata["spx"];
        let quality = spx["parse.outcome"]
            .as_str()
            .filter(|quality| match *quality {
                "ok" | "partial" => true,
                "error" => event["class_uid"].as_u64() == Some(0),
                _ => false,
            })
            .ok_or(StoreError::InvalidEvent("parse_outcome"))?;
        let source = &event["src_endpoint"];
        let destination = &event["dst_endpoint"];
        Ok(ArchiveRow {
            event_id: event_uuid(&metadata["uid"], "metadata.uid")?,
            event_time: millis(&event["time"], "time")?,
            received_at: millis(&spx["received_at"], "metadata.spx.received_at")?,
            class_uid: integer(&event["class_uid"], "class_uid")?,
            category_uid: integer(&event["category_uid"], "category_uid")?,
            activity_id: integer(&event["activity_id"], "activity_id")?,
            type_uid: integer(&event["type_uid"], "type_uid")?,
            severity_id: integer(&event["severity_id"], "severity_id")?,
            ocsf_version: try_text(&metadata["version"], "metadata.version")?,
            contract_version: try_text(&spx["contract_version"], "metadata.spx.contract_version")?,
            input_id: event_uuid(&spx["input_id"], "metadata.spx.input_id")?,
            vendor_name: optional_label(
                metadata["product"].get("vendor_name"),
                "metadata.product.vendor_name",
            )?,
            product_name: optional_label(metadata["product"].get("name"), "metadata.product.name")?,
            parsing_rule_name: optional_label(
                metadata["transformation_info_list"]
                    .get(0)
                    .and_then(|rule| rule.get("name")),
                "metadata.transformation_info_list[].name",
            )?,
            source_record_id: spx
                .get("source_record_id")
                .map(|value| event_uuid(value, "metadata.spx.source_record_id"))
                .transpose()?,
            src_ip: address(source.get("ip"), "src_endpoint.ip")?,
            dst_ip: address(destination.get("ip"), "dst_endpoint.ip")?,
            src_port: source
                .get("port")
                .map(|v| integer(v, "src_endpoint.port"))
                .transpose()?,
            dst_port: destination
                .get("port")
                .map(|v| integer(v, "dst_endpoint.port"))
                .transpose()?,
            event_json: raw,
            parse_outcome: match quality {
                "ok" => "ok",
                "partial" => "partial",
                _ => "error",
            },
        })
    }

    /// 批量写入并等待驱动确认，调用者确认后才能提交 Kafka 位点。
    pub async fn insert(&self, rows: &[ArchiveRow<'_>]) -> Result<(), StoreError> {
        if rows.is_empty() {
            return Ok(());
        }
        tokio::time::timeout(self.timeout, async {
            let client = self.client.clone().with_database(&self.database);
            let mut insert = client.insert::<ArchiveRow<'_>>("events").await?;
            for row in rows {
                insert.write(row).await?;
            }
            insert.end().await
        })
        .await??;
        Ok(())
    }

    /// 按 Event UUID 及时间区间回查受限范围内的原始 JSON。
    pub async fn read(
        &self,
        id: Uuid,
        from_ms: i64,
        to_ms: i64,
    ) -> Result<Option<Value>, StoreError> {
        let client = self.client.clone().with_database(&self.database);
        let query = client
            .query(
                "SELECT event_json FROM events FINAL
            WHERE event_time >= fromUnixTimestamp64Milli(?, 'UTC')
              AND event_time < fromUnixTimestamp64Milli(?, 'UTC') AND event_id = toUUID(?)
            LIMIT 1 SETTINGS max_threads = 2, max_execution_time = 5",
            )
            .bind(from_ms)
            .bind(to_ms)
            .bind(id.to_string());
        let row = tokio::time::timeout(self.timeout, query.fetch_optional::<String>()).await??;
        row.map(|json| {
            serde_json::from_str(&json).map_err(|_| StoreError::InvalidEvent("event_json"))
        })
        .transpose()
    }
}

/// 输出与运行时校验共用定义的 ClickHouse Event DDL。
pub fn render_ddl() -> Result<String, StoreError> {
    let columns: Vec<_> = definitions()?
        .into_iter()
        .map(|column| {
            format!(
                "    {} {} COMMENT '{}'",
                column.name,
                column.kind,
                column.comment.replace('\'', "''")
            )
        })
        .collect();
    Ok(TABLE.replace("{{.}}", &columns.join(",\n")))
}

fn definitions() -> Result<Vec<Definition>, StoreError> {
    serde_json::from_str(COLUMNS).map_err(|_| StoreError::Schema("embedded column definitions"))
}

fn try_text(value: &Value, path: &'static str) -> Result<String, StoreError> {
    value
        .as_str()
        .map(str::to_owned)
        .ok_or(StoreError::InvalidEvent(path))
}

fn optional_label(value: Option<&Value>, path: &'static str) -> Result<Option<String>, StoreError> {
    let label = value.map(|v| try_text(v, path)).transpose()?;
    Ok(label.filter(|s| !s.is_empty()))
}

fn address(value: Option<&Value>, path: &'static str) -> Result<Option<Ipv6Addr>, StoreError> {
    value
        .map(
            |value| match value.as_str().and_then(|s| s.parse::<IpAddr>().ok()) {
                Some(IpAddr::V4(ip)) => Ok(ip.to_ipv6_mapped()),
                Some(IpAddr::V6(ip)) => Ok(ip),
                None => Err(StoreError::InvalidEvent(path)),
            },
        )
        .transpose()
}

fn event_uuid(value: &Value, path: &'static str) -> Result<Uuid, StoreError> {
    value
        .as_str()
        .and_then(|s| Uuid::parse_str(s).ok())
        .filter(|id| !id.is_nil())
        .ok_or(StoreError::InvalidEvent(path))
}

fn integer<T: TryFrom<u64>>(value: &Value, path: &'static str) -> Result<T, StoreError> {
    value
        .as_u64()
        .and_then(|value| T::try_from(value).ok())
        .ok_or(StoreError::InvalidEvent(path))
}

fn millis(value: &Value, path: &'static str) -> Result<i64, StoreError> {
    value
        .as_i64()
        .filter(|value| storable_millis(*value))
        .ok_or(StoreError::InvalidEvent(path))
}
