//! 接入详情的近期诊断索引。完整诊断由 Kafka 保存，Redis 仅暂存定位信息。

use std::{collections::VecDeque, time::Duration};

use serde::{Deserialize, Serialize};
use serde_json::Value;
use uuid::Uuid;

use crate::inputs::retention::{RetentionStatus, SourcePosition};

use super::{Observation, keys};

const MAX_RECENT: isize = 20;
const MAX_PENDING: usize = 1_000;

#[derive(Deserialize, Serialize)]
pub(crate) struct RecentDiagnostic {
    pub id: Uuid,
    pub source_record_id: Uuid,
    pub received_at: i64,
    pub stage: String,
    pub code: String,
    pub raw_data_status: RetentionStatus,
    pub raw_data_expires_at: Option<i64>,
    pub raw_data_position: Option<SourcePosition>,
}

impl Observation {
    /// 缓存 Kafka 已确认诊断的索引。内存满时优先保留最近记录。
    pub(crate) fn record_diagnostic(&self, input: Uuid, id: Uuid, record: &Value) {
        let Some((source_record_id, received_at)) = record["source_record_id"]
            .as_str()
            .and_then(|value| Uuid::parse_str(value).ok())
            .zip(record["received_at"].as_i64())
        else {
            return;
        };
        let Some(stage) = record["stage"].as_str() else {
            return;
        };
        let Some(code) = record["code"]
            .as_str()
            .or_else(|| record["issue"]["code"].as_str())
        else {
            return;
        };
        let Ok(raw_data_status) = serde_json::from_value(record["raw_data_status"].clone()) else {
            return;
        };
        let diagnostic = RecentDiagnostic {
            id,
            source_record_id,
            received_at,
            stage: stage.to_owned(),
            code: code.to_owned(),
            raw_data_status,
            raw_data_expires_at: record["raw_data_expires_at"].as_i64(),
            raw_data_position: serde_json::from_value(record["raw_data_position"].clone()).ok(),
        };
        if let Ok(mut pending) = self.pending_diagnostics.lock() {
            if pending.len() == MAX_PENDING {
                pending.pop_front();
            }
            pending.push_back((input, diagnostic));
        }
    }

    pub(super) async fn flush_diagnostics(
        &self,
        connection: &mut redis::aio::ConnectionManager,
    ) -> bool {
        let pending: VecDeque<_> = match self.pending_diagnostics.lock() {
            Ok(mut pending) => std::mem::take(&mut *pending),
            Err(_) => return false,
        };
        let mut batch = redis::pipe();
        for (input, diagnostic) in pending {
            let key = keys::recent_diagnostics(input);
            let Ok(member) = serde_json::to_string(&diagnostic) else {
                continue;
            };
            batch
                .atomic()
                .cmd("ZADD")
                .arg(&key)
                .arg(diagnostic.received_at)
                .arg(member)
                .ignore()
                .cmd("ZREMRANGEBYRANK")
                .arg(&key)
                .arg(0)
                .arg(-MAX_RECENT - 1)
                .ignore()
                .cmd("EXPIRE")
                .arg(&key)
                .arg(keys::RECENT_DIAGNOSTICS_TTL_SECONDS)
                .ignore();
        }
        batch.is_empty()
            || tokio::time::timeout(Duration::from_secs(1), batch.query_async::<()>(connection))
                .await
                .is_ok_and(|result| result.is_ok())
    }

    /// 由接入标识查找最多 20 条已确认诊断，不返回原文。
    pub(crate) async fn recent_diagnostics(&self, input: Uuid) -> Option<Vec<RecentDiagnostic>> {
        let mut connection = self.redis.clone();
        let mut command = redis::cmd("ZREVRANGE");
        command
            .arg(keys::recent_diagnostics(input))
            .arg(0)
            .arg(MAX_RECENT - 1);
        let rows = tokio::time::timeout(
            Duration::from_secs(1),
            command.query_async::<Vec<String>>(&mut connection),
        )
        .await
        .ok()?
        .ok()?;
        rows.iter()
            .map(|data| serde_json::from_str(data))
            .collect::<Result<Vec<_>, _>>()
            .ok()
    }
}
