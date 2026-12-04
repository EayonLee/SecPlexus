//! SecPlexus IAM 服务授权和审计协议客户端。
#![deny(missing_docs)]

mod audit;
mod authorization;
mod client;
mod types;

/// 从 IAM 权限目录派生的稳定动作标识。
pub mod permissions {
    include!("permissions.gen.rs");
}

pub use client::{Iam, IamError};
pub use types::{AuditEvent, AuditOutcome, Decision, Principal};
