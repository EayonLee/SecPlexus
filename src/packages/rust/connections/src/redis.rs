//! redis-rs 连接配置与可重连的多路复用客户端。

use std::time::Duration;

use redis::{
    AsyncCommands as _,
    aio::{ConnectionManager, ConnectionManagerConfig},
};
use serde::Deserialize;
use spx_config::address;
use url::Url;

use crate::ConnectionError;

#[derive(Deserialize)]
/// 跨服务的 Redis 主机、凭据和 TLS 选项。
pub struct Redis {
    host: String,
    port: String,
    user: String,
    password: String,
    db: String,
    tls: String,
}

impl Redis {
    /// 构造 Redis 驱动 URI。URI 含凭据，只应传给驱动。
    pub fn uri(&self) -> Result<Url, ConnectionError> {
        let scheme = match self.tls.as_str() {
            "false" => "redis",
            "true" => "rediss",
            _ => return Err(ConnectionError::Setting("redis.tls")),
        };
        let db = self
            .db
            .parse::<u32>()
            .map_err(|_| ConnectionError::Setting("redis.db"))?;
        let mut uri = Url::parse(&format!(
            "{scheme}://{}/{db}",
            address(&self.host, &self.port)?
        ))
        .map_err(|_| ConnectionError::Setting("redis"))?;
        uri.set_username(&self.user)
            .map_err(|_| ConnectionError::Setting("redis.user"))?;
        uri.set_password((!self.password.is_empty()).then_some(&self.password))
            .map_err(|_| ConnectionError::Setting("redis.password"))?;
        Ok(uri)
    }
}

/// 建立并验证 Redis 连接。调用服务负责业务键与命令。
///
/// 驱动负责断线重连。调用方尤其不能自动重放确认状态未知的写请求。
pub async fn connect(uri: &str) -> Result<ConnectionManager, redis::RedisError> {
    // redis-rs resolves the process provider when it creates its TLS client.
    // An existing app-selected provider remains in place.
    let _ = rustls::crypto::ring::default_provider().install_default();
    let config = ConnectionManagerConfig::new()
        .set_connection_timeout(Some(Duration::from_secs(3)))
        .set_response_timeout(Some(Duration::from_secs(2)))
        .set_number_of_retries(3);
    let mut connection =
        ConnectionManager::new_with_config(redis::Client::open(uri)?, config).await?;
    connection.ping::<String>().await?;
    Ok(connection)
}
