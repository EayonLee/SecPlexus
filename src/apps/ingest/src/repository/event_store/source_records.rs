//! 来源原文使用独立物理表，写入与授权点查均有固定资源边界。

use clickhouse::Row;
use serde::{Deserialize, Serialize};
use serde_bytes::ByteBuf;
use uuid::Uuid;

use super::{Column, EventStore, StoreError, Table};
use crate::{events::storable_millis, inputs::retention::SourceRecord};

pub(super) const DDL: &str =
    include_str!("../../../migrations/clickhouse/00001_source_records.sql");

const COLUMNS: [(&str, &str); 6] = [
    ("input_id", "UUID"),
    ("received_at", "DateTime64(3, 'UTC')"),
    ("source_record_id", "UUID"),
    ("expires_at", "DateTime64(3, 'UTC')"),
    ("raw_data", "String"),
    ("size_bytes", "UInt32"),
];

#[derive(Row, Serialize)]
pub(crate) struct SourceRow {
    #[serde(with = "clickhouse::serde::uuid")]
    input_id: Uuid,
    received_at: i64,
    #[serde(with = "clickhouse::serde::uuid")]
    source_record_id: Uuid,
    expires_at: i64,
    raw_data: ByteBuf,
    size_bytes: u32,
}

#[derive(Row, Deserialize)]
struct SourceData {
    raw_data: ByteBuf,
    expires_at: i64,
}

/// 已落库且未过期的来源原文。
pub struct ArchivedSource {
    /// 设备发送的完整原字节。
    pub bytes: Vec<u8>,
    /// 授权读取截止时间，UTC Unix 毫秒。
    pub expires_at: i64,
}

impl TryFrom<&SourceRecord> for SourceRow {
    type Error = StoreError;

    fn try_from(record: &SourceRecord) -> Result<Self, Self::Error> {
        let invalid = StoreError::InvalidEvent("source_records");
        if record.input_id.is_nil()
            || record.source_record_id.is_nil()
            || !storable_millis(record.received_at)
            || !storable_millis(record.expires_at)
            || !(1..=365).contains(&((record.expires_at - record.received_at) / 86_400_000))
            || record.raw_data.len() > (512_usize * 1024).div_ceil(3) * 4
        {
            return Err(invalid);
        }
        let bytes = record
            .decode()
            .map_err(|_| StoreError::InvalidEvent("raw_data"))?;
        if bytes.len() > 512 * 1024 {
            return Err(invalid);
        }
        Ok(Self {
            input_id: record.input_id,
            received_at: record.received_at,
            source_record_id: record.source_record_id,
            expires_at: record.expires_at,
            size_bytes: bytes.len() as u32,
            raw_data: ByteBuf::from(bytes),
        })
    }
}

impl EventStore {
    /// 核对原文表及物理留存，归档时不依赖标准事件表可用。
    pub async fn check_source_schema(&self) -> Result<(), StoreError> {
        tokio::time::timeout(self.timeout, self.compare_source_schema()).await?
    }

    async fn compare_source_schema(&self) -> Result<(), StoreError> {
        let columns = self.client
            .query("SELECT ?fields FROM system.columns WHERE database = ? AND table = 'source_records' ORDER BY position")
            .bind(&self.database)
            .fetch_all::<Column>()
            .await?;
        if !columns
            .iter()
            .map(|column| (column.name.as_str(), column.kind.as_str()))
            .eq(COLUMNS)
        {
            return Err(StoreError::Schema("source_records columns"));
        }
        let table = self
            .client
            .query(
                "SELECT ?fields FROM system.tables WHERE database = ? AND name = 'source_records'",
            )
            .bind(&self.database)
            .fetch_one::<Table>()
            .await?;
        let compact = |sql: &str| sql.split_whitespace().collect::<String>().replace('`', "");
        let order = "input_id,received_at,source_record_id";
        // ClickHouse 在 SHOW CREATE 中可以省略作为默认动作的 DELETE。
        let ddl = compact(&table.create_table_query);
        let ttl = ddl
            .rsplit_once("TTL")
            .map(|(_, clause)| clause.split("SETTINGS").next().unwrap_or(clause));
        if table.engine != "ReplacingMergeTree"
            || compact(&table.partition_key) != "toYYYYMM(received_at)"
            || compact(&table.sorting_key) != order
            || compact(&table.primary_key) != order
            || !matches!(
                ttl,
                Some("toDateTime(expires_at)" | "toDateTime(expires_at)DELETE")
            )
        {
            return Err(StoreError::Schema("source_records engine, keys or TTL"));
        }
        Ok(())
    }

    /// 验证归档角色的原文读写权限。
    pub async fn check_source_permissions(&self) -> Result<(), StoreError> {
        let client = self.client.clone().with_database(&self.database);
        let query = client.query("CHECK GRANT SELECT, INSERT ON source_records");
        if tokio::time::timeout(self.timeout, query.fetch_one::<u8>()).await?? != 1 {
            return Err(StoreError::SourcePermissions);
        }
        Ok(())
    }

    /// 在归档边界验证原文信封并解码成待写入的原字节。
    pub(crate) fn project_source(record: &SourceRecord) -> Result<SourceRow, StoreError> {
        SourceRow::try_from(record)
    }

    pub(crate) async fn insert_sources(&self, rows: &[SourceRow]) -> Result<(), StoreError> {
        if rows.is_empty() {
            return Ok(());
        }
        tokio::time::timeout(self.timeout, async {
            let client = self.client.clone().with_database(&self.database);
            let mut insert = client.insert::<SourceRow>("source_records").await?;
            for row in rows {
                insert.write(row).await?;
            }
            insert.end().await
        })
        .await??;
        Ok(())
    }

    /// 按已授权记录的完整定位键读取原字节，查询即时执行到期约束。
    pub async fn read_source(
        &self,
        input_id: Uuid,
        received_at: i64,
        id: Uuid,
    ) -> Result<Option<ArchivedSource>, StoreError> {
        let client = self.client.clone().with_database(&self.database);
        let query = client
            .query(
                "SELECT ?fields FROM source_records FINAL
             WHERE input_id = toUUID(?) AND received_at = fromUnixTimestamp64Milli(?, 'UTC')
             AND source_record_id = toUUID(?) AND expires_at > now64(3, 'UTC')
             LIMIT 1 SETTINGS max_threads = 2, max_execution_time = 5",
            )
            .bind(input_id.to_string())
            .bind(received_at)
            .bind(id.to_string());
        let result =
            tokio::time::timeout(self.timeout, query.fetch_optional::<SourceData>()).await??;
        Ok(result.map(|row| ArchivedSource {
            bytes: row.raw_data.into_vec(),
            expires_at: row.expires_at,
        }))
    }
}
