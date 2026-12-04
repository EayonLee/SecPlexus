//! 基于 Redis 的接入配额和近期流量统计。

mod diagnostics;
mod rate_limit;
mod traffic;

/// 从 Ingest Redis 定义生成的键构造函数。
pub mod keys {
    include!("observation/keys.gen.rs");
}

pub use traffic::{ObservationEvent, Traffic};

use std::{
    collections::{BTreeMap, VecDeque},
    sync::{Arc, Mutex},
    time::Duration,
};

use redis::{AsyncCommands, Script, aio::ConnectionManager};
use uuid::Uuid;

/// 可共享的速率限制和指标采集句柄。
#[derive(Clone)]
pub struct Observation {
    redis: ConnectionManager,
    limiter: Script,
    rejections: Arc<Mutex<BTreeMap<&'static str, (i64, u64)>>>,
    pending: Arc<Mutex<BTreeMap<(Uuid, i64), Traffic>>>,
    pending_diagnostics: Arc<Mutex<VecDeque<(Uuid, diagnostics::RecentDiagnostic)>>>,
}

impl Observation {
    /// 连接并检查 Redis，保留可重连的驱动句柄。
    pub async fn connect(uri: &str) -> Result<Self, redis::RedisError> {
        let redis = spx_connections::redis::connect(uri).await?;
        Ok(Self {
            redis,
            rejections: Arc::new(Mutex::new(BTreeMap::new())),
            pending: Arc::new(Mutex::new(BTreeMap::new())),
            pending_diagnostics: Arc::new(Mutex::new(VecDeque::new())),
            limiter: rate_limit::limiter(),
        })
    }

    /// Log the first protocol rejection and accumulate the rest in the minute window.
    pub(crate) fn receive_rejection(&self, reason: &'static str) {
        let minute = chrono::Utc::now().timestamp().div_euclid(60);
        let Ok(mut pending) = self.rejections.lock() else {
            return;
        };
        let (window, count) = pending.entry(reason).or_insert((minute, 0));
        if *window != minute {
            log_rejections(reason, *window, *count);
            (*window, *count) = (minute, 0);
        }
        if *count == 0 {
            tracing::warn!(
                event = "ingest.receive_rejected",
                reason,
                "Rejected an Ingest record"
            );
        }
        *count = count.saturating_add(1);
    }

    fn flush_rejections(&self) {
        let minute = chrono::Utc::now().timestamp().div_euclid(60);
        if let Ok(mut pending) = self.rejections.lock() {
            pending.retain(|reason, (window, count)| {
                if *window == minute {
                    return true;
                }
                log_rejections(reason, *window, *count);
                false
            });
        }
    }

    /// 检查 Redis 是否可处理当前请求。
    pub async fn ping(&self) -> bool {
        tokio::time::timeout(Duration::from_secs(1), self.redis.clone().ping::<String>())
            .await
            .is_ok_and(|result| result.is_ok())
    }
}

fn log_rejections(reason: &str, minute_utc: i64, count: u64) {
    tracing::warn!(
        event = "ingest.receive_rejection_summary",
        reason,
        minute_utc,
        count,
        "Summarized Ingest receive rejections"
    );
}
