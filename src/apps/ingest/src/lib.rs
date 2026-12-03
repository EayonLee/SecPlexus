//! SecPlexus Ingest 接入、归一化和事件归档。
#![deny(missing_docs)]

pub mod api;
pub mod archive;
pub mod audit_delivery;
pub mod config;
pub mod events;
pub mod inputs;
pub mod kafka;
pub mod observation;
pub mod parsing_rules;
pub mod repository;
pub mod sources;

pub use parsing_rules::{ParseError, ParseLimits};

pub use parsing_rules::preview::{
    PreviewPhase, SampleCandidate, SampleField, SampleResult, render_sample,
};
