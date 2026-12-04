//! SQLx PostgreSQL 连接装配与平台会话约定。

use std::time::Duration;

use serde::Deserialize;
use sqlx::{
    PgPool,
    postgres::{PgConnectOptions, PgPoolOptions, PgSslMode},
};

use crate::ConnectionError;

/// PostgreSQL 的连接地址、数据库、角色与 TLS 模式。
#[derive(Deserialize)]
pub struct Postgres {
    host: String,
    port: String,
    database: String,
    user: String,
    password: String,
    sslmode: String,
}

impl Postgres {
    /// 验证传输参数并构造 SQLx 连接选项。
    pub fn options(&self) -> Result<PgConnectOptions, ConnectionError> {
        spx_config::address(&self.host, &self.port)?;
        if self.database.is_empty() || self.user.is_empty() {
            return Err(ConnectionError::Setting("postgresql.database/user"));
        }
        let sslmode: PgSslMode = self
            .sslmode
            .parse()
            .map_err(|_| ConnectionError::Setting("postgresql.sslmode"))?;
        Ok(PgConnectOptions::new()
            .host(&self.host)
            .port(
                self.port
                    .parse()
                    .ok()
                    .filter(|port| *port > 0)
                    .ok_or(ConnectionError::Setting("postgresql.port"))?,
            )
            .database(&self.database)
            .username(&self.user)
            .password(&self.password)
            .ssl_mode(sslmode))
    }

    /// 打开 SQLx 连接池。每条新连接均使用 UTC 会话时区。
    pub async fn pool(&self) -> Result<PgPool, ConnectionError> {
        Ok(PgPoolOptions::new()
            .acquire_timeout(Duration::from_secs(5))
            .after_connect(|conn, _| {
                Box::pin(async move {
                    sqlx::query("SET TIME ZONE 'UTC'").execute(conn).await?;
                    Ok(())
                })
            })
            .connect_with(self.options()?)
            .await?)
    }
}
