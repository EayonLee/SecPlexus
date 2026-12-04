//! 接入 HTTP 令牌桶，由 Redis 原子更新。

use std::time::Duration;

use redis::Script;
use uuid::Uuid;

use super::{Observation, keys};

pub(super) fn limiter() -> Script {
    Script::new(
        r#"
          local limit = tonumber(ARGV[1])
          local rate = tonumber(ARGV[2])
          local stamp = redis.call('TIME')
          local now = tonumber(stamp[1]) * 1000 + math.floor(tonumber(stamp[2]) / 1000)
          local bucket = redis.call('HMGET', KEYS[1], 'tokens', 'stamp')
          local tokens = tonumber(bucket[1]) or limit
          local then_ms = tonumber(bucket[2]) or now
          tokens = math.min(limit, tokens + math.max(0, now - then_ms) * rate / 1000)
          local allowed = 0
          if tokens >= 1 then
            tokens = tokens - 1
            allowed = 1
          end
          redis.call('HSET', KEYS[1], 'tokens', tokens, 'stamp', now)
          redis.call('EXPIRE', KEYS[1], math.ceil(limit / rate) + 60)
          return allowed
        "#,
    )
}

impl Observation {
    /// 原子消耗一个令牌。Redis 不可用时返回 None，调用方可拒绝推送。
    pub async fn allow(&self, input: Uuid, rate: f64, capacity: u32) -> Option<bool> {
        let mut connection = self.redis.clone();
        let mut invocation = self.limiter.prepare_invoke();
        invocation
            .key(keys::rate_limit(input))
            .arg(capacity)
            .arg(rate);
        tokio::time::timeout(
            Duration::from_secs(1),
            invocation.invoke_async::<bool>(&mut connection),
        )
        .await
        .ok()?
        .ok()
    }
}
