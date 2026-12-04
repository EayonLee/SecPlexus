//! Ingest 的 Kafka 主题管理、分区交接与主题身份。

pub mod admin;
mod assignment;
pub mod source_archive;
pub(crate) mod topic_id;

pub(crate) use self::assignment::Assignment;

pub(crate) mod resources {
    include!("kafka/resources.gen.rs");
}
