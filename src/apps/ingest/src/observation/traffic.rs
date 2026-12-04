//! Ingest 报文和事件统计。Redis bucket 以 UTC 分钟分组。

use std::{mem, time::Duration};

use chrono::{DateTime, Utc};
use serde::Serialize;
use uuid::Uuid;

use super::{Observation, keys};

/// 按接入汇总的窗口计数及最近活动时间。
#[derive(Default, Serialize)]
pub struct Traffic {
    /// 全部候选成功归一化的报文数。
    pub parsed: u64,
    /// 仅部分候选可归一化的报文数。
    pub partial: u64,
    /// 没有得到可归类事件的报文数。
    pub unclassified: u64,
    /// 无法执行或输出无效的报文数。
    pub parse_failed: u64,
    /// 原始报文未命中规则条件的次数。
    pub skipped: u64,
    /// 收到的报文数。
    pub received: u64,
    /// 无法处理并已丢弃的 Syslog 报文数。
    pub discarded: u64,
    /// 发布得到 Kafka 确认的报文数。
    pub confirmed: u64,
    /// Kafka 已确认的标准事件数。
    pub output_events: u64,
    /// 窗口内最后一次接收时间，缺失表示没有记录。
    pub last_received: Option<DateTime<Utc>>,
    /// 窗口内最后一次发布确认时间，缺失表示没有记录。
    pub last_confirmed: Option<DateTime<Utc>>,
}

/// 一次流量观测。解析结论以原报文计，输出确认以事件计。
pub enum ObservationEvent {
    /// 收到一个完整报文。
    Received,
    /// 报文内所有候选通过校验。
    Parsed,
    /// 报文同时产生事件与诊断。
    Partial,
    /// 报文只包含无法识别事件类的候选。
    Unclassified,
    /// 报文未生成可用事件且有解析错误。
    ParseFailed,
    /// 原始报文未命中规则条件。
    Skipped,
    /// Syslog 报文超限、过载或无法投递，被接收端丢弃。
    Discarded,
    /// 报文的所有输出得到 Kafka 确认。
    Confirmed,
    /// 一条标准事件得到 Kafka 确认。
    OutputConfirmed,
}

impl ObservationEvent {
    pub(crate) fn parsing_result(valid: usize, invalid: usize, unknown: usize) -> Self {
        match (valid, invalid) {
            (0, count) if count > 0 && count == unknown => Self::Unclassified,
            (0, _) => Self::ParseFailed,
            (_, 0) => Self::Parsed,
            _ => Self::Partial,
        }
    }
}

impl Observation {
    /// 在当前进程按分钟累计接入统计，由后台批量刷出。
    pub fn record(&self, input: Uuid, event: ObservationEvent) {
        let now = Utc::now();
        let minute = now.timestamp().div_euclid(60);
        let Ok(mut pending) = self.pending.lock() else {
            return;
        };
        let stats = pending.entry((input, minute)).or_default();
        match event {
            ObservationEvent::Received => {
                stats.received += 1;
                stats.last_received = Some(now);
            }
            ObservationEvent::Confirmed => {
                stats.confirmed += 1;
                stats.last_confirmed = Some(now);
            }
            ObservationEvent::Parsed => stats.parsed += 1,
            ObservationEvent::ParseFailed => stats.parse_failed += 1,
            ObservationEvent::Skipped => stats.skipped += 1,
            ObservationEvent::Discarded => stats.discarded += 1,
            ObservationEvent::Unclassified => stats.unclassified += 1,
            ObservationEvent::Partial => stats.partial += 1,
            ObservationEvent::OutputConfirmed => stats.output_events += 1,
        }
    }

    /// 把聚合计数刷到 Redis。确认状态未知的批次不重复计数。
    pub async fn flush(&self) -> bool {
        self.flush_rejections();
        let pending = match self.pending.lock() {
            Ok(mut pending) => mem::take(&mut *pending),
            Err(_) => return false,
        };
        let mut connection = self.redis.clone();
        for chunk in pending.iter().collect::<Vec<_>>().chunks(100) {
            let mut command = redis::pipe();
            for ((input, minute), stats) in chunk {
                let key = keys::traffic(*input, *minute);
                for (field, count) in [
                    ("parsed", stats.parsed),
                    ("partial", stats.partial),
                    ("unclassified", stats.unclassified),
                    ("parse_failed", stats.parse_failed),
                    ("skipped", stats.skipped),
                    ("received", stats.received),
                    ("discarded", stats.discarded),
                    ("confirmed", stats.confirmed),
                    ("output_events", stats.output_events),
                ] {
                    if count > 0 {
                        command
                            .cmd("HINCRBY")
                            .arg(&key)
                            .arg(field)
                            .arg(count)
                            .ignore();
                    }
                }
                for (field, time) in [
                    ("last_received", stats.last_received),
                    ("last_confirmed", stats.last_confirmed),
                ] {
                    if let Some(time) = time {
                        command.cmd("EVAL").arg("local v = redis.call('HGET',KEYS[1],ARGV[1]); if not v or tonumber(v) < tonumber(ARGV[2]) then redis.call('HSET',KEYS[1],ARGV[1],ARGV[2]); end; return 1")
                            .arg(1).arg(&key).arg(field).arg(time.timestamp_millis()).ignore();
                    }
                }
                command
                    .cmd("EXPIRE")
                    .arg(&key)
                    .arg(keys::TRAFFIC_TTL_SECONDS)
                    .ignore();
            }
            if !tokio::time::timeout(
                Duration::from_secs(1),
                command.query_async::<()>(&mut connection),
            )
            .await
            .is_ok_and(|result| result.is_ok())
            {
                // A timed-out write may have completed. Do not replay increments that could be duplicated.
                return false;
            }
        }
        self.flush_diagnostics(&mut connection).await
    }

    /// 读取接入的窗口计数和时间。查询失败时返回 None。
    pub async fn traffic(&self, input: Uuid) -> Option<Traffic> {
        let mut connection = self.redis.clone();
        let minute = Utc::now().timestamp().div_euclid(60);
        let mut command = redis::pipe();
        for minute in minute - 4..=minute {
            command
                .cmd("HMGET")
                .arg(keys::traffic(input, minute))
                .arg(&[
                    "parsed",
                    "partial",
                    "unclassified",
                    "parse_failed",
                    "skipped",
                    "received",
                    "discarded",
                    "confirmed",
                    "output_events",
                    "last_received",
                    "last_confirmed",
                ]);
        }
        let samples = tokio::time::timeout(
            Duration::from_secs(1),
            command.query_async::<Vec<Vec<Option<i64>>>>(&mut connection),
        )
        .await
        .ok()?
        .ok()?;
        let mut traffic = Traffic::default();
        for sample in samples {
            if let [
                parsed,
                partial,
                unclassified,
                failed,
                skipped,
                received,
                discarded,
                confirmed,
                output_events,
                last_received,
                last_confirmed,
            ] = sample.as_slice()
            {
                let count = |value: &Option<i64>| {
                    value
                        .and_then(|value| u64::try_from(value).ok())
                        .unwrap_or(0)
                };
                traffic.parsed += count(parsed);
                traffic.partial += count(partial);
                traffic.unclassified += count(unclassified);
                traffic.parse_failed += count(failed);
                traffic.skipped += count(skipped);
                traffic.received += count(received);
                traffic.discarded += count(discarded);
                traffic.confirmed += count(confirmed);
                traffic.output_events += count(output_events);
                traffic.last_received = last_received
                    .and_then(DateTime::from_timestamp_millis)
                    .or(traffic.last_received);
                traffic.last_confirmed = last_confirmed
                    .and_then(DateTime::from_timestamp_millis)
                    .or(traffic.last_confirmed);
            }
        }
        Some(traffic)
    }
}
