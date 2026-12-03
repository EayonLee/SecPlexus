//! ClickHouse HTTP 驱动及其 TLS、账号配置。

use serde::Deserialize;
use spx_config::address;
use url::Url;

use crate::ConnectionError;

/// ClickHouse 的服务地址、账号和数据库。
#[derive(Deserialize)]
pub struct ClickHouse {
    host: String,
    port: String,
    database: String,
    username: String,
    password: String,
    tls: String,
}

impl ClickHouse {
    /// 返回原生驱动，由调用服务声明目标表、批次和查询时限。
    pub fn client(&self) -> Result<clickhouse::Client, ConnectionError> {
        let protocol = match self.tls.as_str() {
            "true" => "https",
            "false" => "http",
            _ => return Err(ConnectionError::Setting("clickhouse.tls")),
        };
        let endpoint = Url::parse(&format!(
            "{protocol}://{}",
            address(&self.host, &self.port)?
        ))
        .map_err(|_| ConnectionError::Setting("clickhouse.host"))?;
        Ok(clickhouse::Client::default()
            .with_url(endpoint.to_string())
            .with_user(&self.username)
            .with_password(&self.password))
    }

    /// 当前服务连接的数据库名。
    pub fn database(&self) -> &str {
        &self.database
    }
}
