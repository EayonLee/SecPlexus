//! 单条接入的原始日志留存预算、传输表示和结果。

use base64::{Engine, engine::general_purpose::STANDARD};
use serde::{Deserialize, Serialize};
use uuid::Uuid;

/// 接入拥有的原始记录留存设置。
#[derive(Clone, Copy, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct RawRetention {
    /// 是否允许保存来源原字节。
    pub enabled: bool,
    /// 原文在 ClickHouse 的保留天数。
    pub days: u16,
    /// 每条原文允许保存的字节数。
    pub max_bytes: usize,
}

impl RawRetention {
    pub(crate) fn valid(self) -> bool {
        (1..=365).contains(&self.days) && (1..=512 * 1024).contains(&self.max_bytes)
    }
}

/// 发布前得到的留存结果。Queued 只表示 Kafka 已经确认。
#[derive(Clone, Copy, Deserialize, Serialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum RetentionStatus {
    Disabled,
    SizeExceeded,
    Queued,
}

/// Kafka 确认的原文位置。归档读取用它区分积压与永久缺失。
#[derive(Clone, Copy, Deserialize, Serialize)]
pub(crate) struct SourcePosition {
    pub partition: i32,
    pub offset: i64,
}

/// 原文发布的结果。只有已确认发布同时具有位置及保留期。
#[derive(Clone, Copy)]
pub(crate) enum RawDelivery {
    Disabled,
    SizeExceeded,
    Queued {
        expires_at: i64,
        position: SourcePosition,
    },
}

impl RawDelivery {
    pub fn status(self) -> RetentionStatus {
        match self {
            Self::Disabled => RetentionStatus::Disabled,
            Self::SizeExceeded => RetentionStatus::SizeExceeded,
            Self::Queued { .. } => RetentionStatus::Queued,
        }
    }

    pub fn receipt(self) -> Option<(i64, SourcePosition)> {
        match self {
            Self::Queued {
                expires_at,
                position,
            } => Some((expires_at, position)),
            _ => None,
        }
    }
}

/// Kafka 上的完整原文和查找键。字节使用 Base64 传输。
#[derive(Deserialize, Serialize)]
pub(crate) struct SourceRecord {
    pub input_id: Uuid,
    pub source_record_id: Uuid,
    pub received_at: i64,
    pub expires_at: i64,
    pub raw_data: String,
}

impl SourceRecord {
    /// 512 KiB 原始字节经 Base64 编码后，加上 JSON 信封的传输上限。
    pub(crate) const MAX_WIRE_BYTES: usize = 704 * 1024;

    pub(crate) fn new(
        policy: RawRetention,
        input_id: Uuid,
        id: Uuid,
        received_at: i64,
        bytes: &[u8],
    ) -> Self {
        Self {
            input_id,
            source_record_id: id,
            received_at,
            expires_at: received_at.saturating_add(i64::from(policy.days) * 86_400_000),
            raw_data: STANDARD.encode(bytes),
        }
    }

    pub(crate) fn decode(&self) -> Result<Vec<u8>, base64::DecodeError> {
        STANDARD.decode(&self.raw_data)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn raw_record_round_trips_binary_without_changing_bytes() {
        let bytes = b" \x00\xff{}\r\n";
        let record = SourceRecord::new(
            RawRetention {
                enabled: true,
                days: 3,
                max_bytes: 128,
            },
            Uuid::new_v4(),
            Uuid::new_v4(),
            1_787_000_000_000,
            bytes,
        );
        let decoded: SourceRecord =
            serde_json::from_slice(&serde_json::to_vec(&record).unwrap()).unwrap();
        assert_eq!(decoded.decode().unwrap(), bytes);
        assert_eq!(decoded.expires_at - decoded.received_at, 3 * 86_400_000);
    }
}
