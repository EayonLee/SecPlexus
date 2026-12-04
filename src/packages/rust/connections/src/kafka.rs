//! librdkafka 连接地址、传输协议和 SASL 凭据。

use rdkafka::ClientConfig;
use serde::Deserialize;
use spx_config::address;

use crate::ConnectionError;

/// Kafka 传输层配置。服务自行选择生产、消费及交付策略。
#[derive(Deserialize)]
pub struct Security {
    security_protocol: String,
    #[serde(default)]
    sasl_username: String,
    #[serde(default)]
    sasl_password: String,
    #[serde(default)]
    sasl_mechanism: String,
    #[serde(default)]
    tls_ca_file: String,
}

impl Security {
    /// 用于由上层明确允许匿名明文的入口。
    pub fn plaintext() -> Self {
        Self {
            security_protocol: "plaintext".into(),
            sasl_username: String::new(),
            sasl_password: String::new(),
            sasl_mechanism: String::new(),
            tls_ca_file: String::new(),
        }
    }

    /// 生成含认证参数的原生配置。调用方不可将配置值写入日志。
    pub fn client(&self, brokers: &str) -> Result<ClientConfig, ConnectionError> {
        let mut settings = ClientConfig::new();
        if brokers.split(',').any(|broker| !valid_broker(broker))
            || !matches!(
                self.security_protocol.as_str(),
                "plaintext" | "ssl" | "sasl_plaintext" | "sasl_ssl"
            )
        {
            return Err(ConnectionError::Setting("kafka.brokers/security_protocol"));
        }
        settings
            .set("bootstrap.servers", brokers)
            .set("security.protocol", &self.security_protocol)
            .set("socket.timeout.ms", "10000");
        if self.security_protocol.starts_with("sasl_") {
            if self.sasl_username.is_empty()
                || self.sasl_password.is_empty()
                || !matches!(
                    self.sasl_mechanism.as_str(),
                    "PLAIN" | "SCRAM-SHA-256" | "SCRAM-SHA-512"
                )
            {
                return Err(ConnectionError::Setting("kafka.sasl"));
            }
            settings
                .set("sasl.mechanism", &self.sasl_mechanism)
                .set("sasl.username", &self.sasl_username)
                .set("sasl.password", &self.sasl_password);
        }
        if self.security_protocol.ends_with("ssl") && !self.tls_ca_file.is_empty() {
            settings.set("ssl.ca.location", &self.tls_ca_file);
        }
        Ok(settings)
    }
}

/// 校验一个带端口的 broker 地址，IPv6 字面量必须用方括号括起。
pub fn valid_broker(broker: &str) -> bool {
    broker.trim().rsplit_once(':').is_some_and(|(host, port)| {
        (!host.contains(':') || (host.starts_with('[') && host.ends_with(']')))
            && address(host, port).is_ok()
    })
}
