//! 接入协议、管理参数及运行时读取的数据库行。
use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sqlx::{FromRow, types::Json};

use super::RawRetention;
use crate::parsing_rules::RuleDefinition;
use uuid::Uuid;

include!("protocol.gen.rs");

/// 新建接入要求的业务参数。协议专有项在配置边界校验。
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct InputCreate {
    /// 独立于协议的原文留存配置，默认关闭。
    pub raw_retention: Option<RawRetention>,
    /// 数据接入显示名称。
    pub name: String,
    /// 该接入使用的唯一协议。
    pub protocol: Protocol,
    /// 此接入绑定的唯一规则 UUID。创建时允许为空。
    pub parsing_rule_id: Option<Uuid>,
    /// 绑定时要求当前规则等于该版本。
    pub expected_parsing_rule_version: Option<i64>,
    /// Syslog TCP/UDP 监听端口。
    pub syslog_port: Option<u16>,
    /// 外部 Kafka 地址，含端口。
    #[serde(default)]
    pub kafka_brokers: Vec<String>,
    /// 外部 Kafka 主题。
    pub kafka_topic: Option<String>,
    /// 部署管理员登记的 Kafka 凭据名称。
    #[serde(default)]
    pub kafka_credential: String,
    /// 首次消费时的位点策略。
    pub kafka_start_position: Option<String>,
}

/// 变更数据接入。缺失的可选项保留已有设置。
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct InputUpdate {
    /// 使用新一版报文留存策略。缺省保留旧设置。
    pub raw_retention: Option<RawRetention>,
    /// 新的显示名称。
    pub name: Option<String>,
    /// 要替换绑定的规则 UUID。
    pub parsing_rule_id: Option<Uuid>,
    /// 替换绑定时检查的规则版本。
    pub expected_parsing_rule_version: Option<i64>,
    /// 显式解除规则绑定，要求同时满足启停约束。
    #[serde(default)]
    pub unbind_parsing_rule: bool,
    /// 设置接入启用状态。启用要求先绑定规则。
    pub enabled: Option<bool>,
    /// 替换 HTTP 设备令牌，原令牌随新代次失效。
    #[serde(default)]
    pub rotate_token: bool,
}

/// 管理面读模型，包含持久化接入配置和乐观并发控制所需版本。
#[derive(FromRow)]
pub(crate) struct InputRecord {
    pub id: Uuid,
    pub name: String,
    pub vendor_name: Option<String>,
    pub product_name: Option<String>,
    pub protocol: String,
    pub parsing_rule_id: Option<Uuid>,
    /// 数据库中的协议专有 JSONB 配置，由对应接入协议解释。
    pub configuration: Value,
    pub enabled: bool,
    /// 接入配置的单调递增版本。
    pub revision: i64,
    /// HTTP 设备令牌当前代次，轮换时递增。
    pub credential_generation: i64,
    pub created_at: DateTime<Utc>,
    pub updated_at: DateTime<Utc>,
}

/// 接收面使用的已启用接入与绑定规则快照，来自同一次查询。
#[derive(FromRow)]
pub(crate) struct ActiveInput {
    pub id: Uuid,
    pub name: String,
    pub vendor_name: String,
    pub product_name: String,
    pub protocol: String,
    /// 数据库中的协议专有 JSONB 配置，由对应接入协议解释。
    pub configuration: Value,
    /// 接入配置的单调递增版本。
    pub revision: i64,
    pub rule_id: Uuid,
    /// 查询时绑定规则的版本，与规则 ID 一起标识可复用的已编译程序。
    pub rule_version: i64,
    pub rule_name: String,
    pub definition: Json<RuleDefinition>,
    pub created_at: DateTime<Utc>,
}
