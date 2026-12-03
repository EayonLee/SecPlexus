//! 平台通用 HTTP 返回结构和稳定结果码。业务字段和许可由调用服务定义。
#![deny(missing_docs)]

use serde::{Deserialize, Serialize};
use uuid::Uuid;

#[cfg(feature = "axum")]
pub mod axum;

include!("codes.gen.rs");

/// 平台结果码的 HTTP 状态及默认公开提示。
pub struct Definition {
    /// 目录指定的 HTTP 状态。
    pub status: u16,
    /// 可返回给客户端的默认提示。
    pub message: &'static str,
}

/// 普通 JSON API 的公共返回结构。
#[derive(Deserialize, Serialize)]
pub struct Envelope<T> {
    /// 跨服务的稳定结果码。
    pub code: Code,
    /// 目录内的默认提示或该动作的具体反馈。
    pub message: String,
    /// 业务接口决定的数据。错误响应为 JSON null。
    pub data: T,
    /// 对应本次请求的关联标识。
    pub request_id: Uuid,
    /// 客户端可用于定位表单错误的字段路径。
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub field_errors: Vec<FieldError>,
}

impl<T> Envelope<T> {
    /// 用平台默认消息构造结果。
    pub fn new(code: Code, request_id: Uuid, data: T) -> Self {
        Self {
            code,
            request_id,
            data,
            message: code.definition().message.to_owned(),
            field_errors: Vec::new(),
        }
    }
}

/// 标出失败的字段和它所违反的约束。
#[derive(Clone, Deserialize, Serialize)]
pub struct FieldError {
    /// 请求 DTO 中的字段路径，数组可带原始下标。
    pub field: String,
    /// 调用服务定义的稳定约束码。
    pub code: String,
    /// 长度或数量限制。单位由该接口定义。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub limit: Option<u64>,
    /// 请求的实际长度或数量，和 limit 使用相同单位。
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub actual: Option<u64>,
}
