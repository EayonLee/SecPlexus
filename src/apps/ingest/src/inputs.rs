//! 数据接入的业务对象、配置与在线处理入口。

mod configuration;
mod execution;
/// Kafka 记录的稳定身份及归一化结果。
pub mod kafka_record;
mod model;
pub(crate) mod retention;
pub use retention::RawRetention;
mod receive;

pub(crate) use self::configuration::{configuration, digest_token, issue_token};
pub(crate) use self::model::{ActiveInput, InputRecord};
pub use self::model::{InputCreate, InputUpdate, Protocol};
pub use self::receive::{ExecutionCapacity, ReceiveError, Receiver};
