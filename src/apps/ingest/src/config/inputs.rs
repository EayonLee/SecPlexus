//! HTTP、Syslog 和外部 Kafka 接入配置。

use std::{collections::BTreeMap, num::NonZeroUsize};

use rdkafka::ClientConfig;
use serde::Deserialize;
use spx_connections::kafka::{Security, valid_broker};

use super::ConfigError;

/// 三种接入协议的全局配置。
#[derive(Deserialize)]
pub struct InputSettings {
    /// 设备推送限额。
    pub http: HttpSettings,
    /// Syslog 监听和分帧设置。
    pub syslog: SyslogSettings,
    /// 外部 Kafka 连接和刷新设置。
    pub kafka: ExternalKafka,
}

/// 外部 Kafka 的刷新节奏和部署管理员登记的连接凭据。
#[derive(Deserialize)]
pub struct ExternalKafka {
    /// 已启用入口的配置刷新周期。
    pub reload_interval: String,
    credentials: BTreeMap<String, SourceCredential>,
}

#[derive(Deserialize)]
struct SourceCredential {
    brokers: Vec<String>,
    #[serde(flatten)]
    security: Security,
}

impl ExternalKafka {
    /// 启动时验证已定义的连接，不等到数据接入首次启用。
    pub fn validate_credentials(&self) -> Result<(), ConfigError> {
        for value in self.credentials.values() {
            value.security.client(&value.brokers.join(","))?;
        }
        Ok(())
    }

    /// 按用户名指定的凭据名装配连接，并验证其 broker 范围。
    pub fn connect(
        &self,
        configured: &[String],
        credential: &str,
    ) -> Result<ClientConfig, ConfigError> {
        if configured.is_empty() || configured.iter().any(|broker| !valid_broker(broker)) {
            return Err(ConfigError::Setting("input.kafka.brokers"));
        }
        let brokers = configured.join(",");
        if credential.is_empty() {
            return Ok(Security::plaintext().client(&brokers)?);
        }
        let options = self
            .credentials
            .get(credential)
            .ok_or(ConfigError::Setting("input.kafka.credential"))?;
        if !configured
            .iter()
            .all(|broker| options.brokers.contains(broker))
        {
            return Err(ConfigError::Setting(
                "input.kafka.credential brokering scope",
            ));
        }
        Ok(options.security.client(&brokers)?)
    }
}

/// 从 YAML 读取的设备推送限额。
#[derive(Deserialize)]
pub struct HttpSettings {
    max_body_bytes: String,
    max_concurrent_requests: String,
    rate_per_sec: String,
    rate_burst: String,
}

/// 已校验的 HTTP 上限，服务还会按内存预算约束实际并发。
pub struct HttpLimits {
    /// 单次请求正文上限，单位字节。
    pub body_bytes: usize,
    /// 当前进程同时接收的请求数量。
    pub concurrency: NonZeroUsize,
    /// 每个接入每秒可接收的请求数。
    pub rate: f64,
    /// 每个接入允许的瞬时突发请求数。
    pub burst: u32,
}

impl HttpSettings {
    /// 校验正文、并发和令牌桶参数。
    pub fn limits(&self) -> Result<HttpLimits, ConfigError> {
        let bytes = self
            .max_body_bytes
            .parse::<usize>()
            .ok()
            .filter(|value| (1..=128 * 1024 * 1024).contains(value))
            .ok_or(ConfigError::Setting("input.http.max_body_bytes"))?;
        let requests = self
            .max_concurrent_requests
            .parse::<NonZeroUsize>()
            .ok()
            .filter(|value| value.get() <= 1024)
            .ok_or(ConfigError::Setting("input.http.max_concurrent_requests"))?;
        let rate = self
            .rate_per_sec
            .parse::<f64>()
            .ok()
            .filter(|rate| (0.001..=1_000_000.0).contains(rate))
            .ok_or(ConfigError::Setting("input.http.rate_per_sec"))?;
        let burst = self
            .rate_burst
            .parse::<u32>()
            .ok()
            .filter(|burst| (1..=1_000_000).contains(burst))
            .ok_or(ConfigError::Setting("input.http.rate_burst"))?;
        Ok(HttpLimits {
            body_bytes: bytes,
            concurrency: requests,
            rate,
            burst,
        })
    }
}

/// Syslog 监听、分帧和配置刷新参数。
#[derive(Deserialize)]
pub struct SyslogSettings {
    /// 监听地址。空值使用 HTTP 监听主机。
    pub host: String,
    /// 单条 TCP 帧或 UDP 报文的字节上限。
    pub frame_max_bytes: String,
    /// 监听配置的刷新周期。
    pub reload_interval: String,
}
