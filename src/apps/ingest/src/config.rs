//! Ingest 部署键及各运行角色所需的类型化配置。

mod archive;
mod inputs;
mod kafka;
mod parsing;

use std::path::Path;

use serde::Deserialize;
use spx_config::address;
use spx_connections::{ConnectionError, postgres::Postgres, redis::Redis};
use thiserror::Error;
use url::Url;

use crate::repository::event_store::StoreError;

pub use spx_config::duration;

pub use self::{
    archive::{ArchiveSettings, ClickHouse},
    inputs::{ExternalKafka, HttpLimits, InputSettings},
    kafka::{Kafka, Topics},
    parsing::{PipelineSettings, PreviewSettings},
};

/// 加载、校验或装配 Ingest 配置时可安全报告的错误。
#[derive(Error, Debug)]
pub enum ConfigError {
    /// 模板加载或公共值格式错误。
    #[error(transparent)]
    Load(#[from] spx_config::Error),
    /// Ingest 专有字段的值不符合部署契约。
    #[error("Invalid setting {0}")]
    Setting(&'static str),
    /// PostgreSQL、Redis、Kafka 或 ClickHouse 的共享连接参数错误。
    #[error(transparent)]
    Connection(#[from] ConnectionError),
    /// Event 存储配置不符合仓库约定。
    #[error(transparent)]
    ClickHouse(#[from] StoreError),
}

/// 从部署文件加载的完整 Ingest 配置。运行角色校验它实际使用的依赖。
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Config {
    /// HTTP 监听地址。
    pub app: Endpoint,
    /// IAM 服务地址与独立服务凭据。
    pub iam: IamSettings,
    /// 业务库 PostgreSQL 连接。
    pub postgresql: Postgres,
    /// 平台内部事件交付使用的 Kafka 连接与主题。
    pub kafka: Kafka,
    /// Event 归档与读取连接。
    pub clickhouse: ClickHouse,
    /// 归档批次和探测时限。
    pub events: ArchiveSettings,
    /// 日志输出与轮转。
    pub logging: spx_logging::Config,
    /// 管理预览的样例上限。
    pub preview: PreviewSettings,
    /// 协议入口的参数。
    pub input: InputSettings,
    /// 在线解析容量。
    pub pipeline: PipelineSettings,
    /// 配额与运行指标连接。
    pub redis: Redis,
}

/// 服务授权和审计投递的 IAM 连接设置。
#[derive(Deserialize)]
pub struct IamSettings {
    host: String,
    port: String,
    token: String,
}

impl IamSettings {
    /// 构造共享 IAM 客户端，校验服务地址与凭据。
    pub fn client(&self) -> Result<spx_iam_client::Iam, ConfigError> {
        let origin = Url::parse(&format!("http://{}", address(&self.host, &self.port)?))
            .map_err(|_| ConfigError::Setting("iam.host"))?;
        spx_iam_client::Iam::new(origin, self.token.clone())
            .map_err(|_| ConfigError::Setting("iam"))
    }
}

impl Config {
    /// 加载 Ingest 的部署配置，未给路径时用内置模板。
    pub fn load(path: Option<&Path>) -> Result<Self, ConfigError> {
        Ok(spx_config::load(path, include_str!("../config.yaml"))?)
    }
}

/// 从部署配置派生的 HTTP 监听地址。
#[derive(Deserialize)]
pub struct Endpoint {
    /// 监听 IP 或主机名。
    pub host: String,
    /// 监听端口，取值 1 至 65535。
    pub port: String,
}

impl Endpoint {
    /// 校验并格式化监听地址，支持 IPv6。
    pub fn address(&self) -> Result<String, ConfigError> {
        Ok(address(&self.host, &self.port)?)
    }
}
