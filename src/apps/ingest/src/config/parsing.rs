//! 在线解析的资源预算和管理预览上限。

use std::num::NonZeroUsize;

use serde::Deserialize;

use super::ConfigError;

/// 工作线程数与在线原始报文容量。
#[derive(Deserialize)]
pub struct PipelineSettings {
    workers: String,
    max_in_flight_bytes: String,
}

impl PipelineSettings {
    /// 返回当前进程的报文总预算，单位字节。
    pub fn max_in_flight_bytes(&self) -> Result<NonZeroUsize, ConfigError> {
        self.max_in_flight_bytes
            .parse::<NonZeroUsize>()
            .ok()
            .filter(|value| value.get() <= u32::MAX as usize)
            .ok_or(ConfigError::Setting("pipeline.max_in_flight_bytes"))
    }

    /// 返回解析工作线程数，配置为零时读取运行时并行度。
    pub fn workers(&self) -> Result<usize, ConfigError> {
        match self.workers.parse::<usize>() {
            Ok(0) => Ok(std::thread::available_parallelism().map_or(1, NonZeroUsize::get)),
            Ok(value @ 1..=256) => Ok(value),
            _ => Err(ConfigError::Setting("pipeline.workers")),
        }
    }
}

/// 解析规则管理预览限制。
#[derive(Deserialize)]
pub struct PreviewSettings {
    sample_bytes: String,
}

impl PreviewSettings {
    /// 返回单条预览样例的 UTF-8 字节上限。
    pub fn sample_bytes(&self) -> Result<NonZeroUsize, ConfigError> {
        self.sample_bytes
            .parse::<NonZeroUsize>()
            .ok()
            .filter(|limit| limit.get() <= 4 * 1024 * 1024)
            .ok_or(ConfigError::Setting("preview.sample_bytes"))
    }
}
