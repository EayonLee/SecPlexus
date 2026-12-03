//! 为服务进程装配 tracing 输出。日志文件在后台写入，由进程持有刷新守卫。
#![deny(missing_docs)]

use std::{
    error::Error,
    fs::{self, OpenOptions},
    io,
    path::Path,
};

use chrono::{TimeDelta, Utc};
use file_rotate::{
    ContentLimit, FileRotate,
    compression::Compression,
    suffix::{AppendTimestamp, FileLimit, SuffixScheme, TimestampSuffix},
};
mod config;
mod format;

pub use config::{Config, Settings};
use tracing_appender::non_blocking::{NonBlockingBuilder, WorkerGuard};
use tracing_subscriber::fmt::writer::{BoxMakeWriter, MakeWriterExt};

const SUFFIX_FORMAT: &str = "%Y%m%dT%H%M%S%9fZ";

/// 在同一套 UTC 归档名称上应用数量、年龄两个保留上限。
struct Retention {
    backups: usize,
    age: TimeDelta,
}

impl SuffixScheme for Retention {
    type Repr = TimestampSuffix;

    fn rotate_file(
        &mut self,
        _path: &Path,
        newest: Option<&Self::Repr>,
        current: &Option<Self::Repr>,
    ) -> io::Result<Self::Repr> {
        let timestamp = Utc::now().format(SUFFIX_FORMAT).to_string();
        // 系统时钟回拨时继续使用递增序号，避免覆盖已归档的文件。
        if let Some(latest) = current.as_ref().or(newest)
            && latest.timestamp >= timestamp
        {
            return Ok(TimestampSuffix {
                timestamp: latest.timestamp.clone(),
                number: Some(latest.number.unwrap_or(0) + 1),
            });
        }
        Ok(TimestampSuffix {
            timestamp,
            number: None,
        })
    }

    fn parse(&self, suffix: &str) -> Option<Self::Repr> {
        let mut parser = AppendTimestamp::default(FileLimit::Unlimited);
        parser.format = SUFFIX_FORMAT;
        parser.parse(suffix)
    }

    fn too_old(&self, suffix: &Self::Repr, position: usize) -> bool {
        position >= self.backups
            || suffix.timestamp < (Utc::now() - self.age).format(SUFFIX_FORMAT).to_string()
    }
}

/// 安装全局 JSON subscriber。调用方应持有返回守卫直到退出，并为每个进程独占配置文件路径。
pub fn init(
    settings: Settings,
    service: &'static str,
) -> Result<Option<WorkerGuard>, Box<dyn Error>> {
    let mut guard = None;
    let writer = if let Some(path) = settings.file {
        if let Some(parent) = path
            .parent()
            .filter(|parent| !parent.as_os_str().is_empty())
        {
            fs::create_dir_all(parent).map_err(|_| "Could not create service log directory")?;
        }
        let mut options = OpenOptions::new();
        options.create(true).read(true).append(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt as _;
            options.mode(0o640);
        }
        options
            .open(&path)
            .map_err(|_| "Could not open service log file")?;
        let file = FileRotate::new(
            path,
            Retention {
                backups: settings.max_backups,
                age: TimeDelta::days(settings.max_age_days),
            },
            ContentLimit::BytesSurpassed(settings.rotate_bytes),
            if settings.compress {
                Compression::OnRotate(0)
            } else {
                Compression::None
            },
            Some(options),
        );
        let (file, worker) = NonBlockingBuilder::default().lossy(false).finish(file);
        guard = Some(worker);
        if settings.stdout {
            BoxMakeWriter::new(io::stdout.and(file))
        } else {
            BoxMakeWriter::new(file)
        }
    } else {
        BoxMakeWriter::new(io::stdout)
    };
    tracing_subscriber::fmt()
        .with_max_level(settings.level)
        .with_writer(writer)
        .event_format(format::ServiceJson(service))
        .try_init()
        .map_err(|_| "Could not install service logger")?;
    Ok(guard)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn writes_structured_json_and_rotates_to_bounded_utc_archives() {
        let directory = tempfile::tempdir().unwrap();
        let file = directory.path().join("service.log");
        let yaml = format!(
            "level: info\nstdout: 'false'\nfile: {:?}\nmax_size_mb: '1'\nmax_backups: '2'\nmax_age_days: '1'\ncompress: 'true'\n",
            file
        );
        let config: Config = spx_config::load(None, &yaml).unwrap();
        let mut settings = config.settings().unwrap();
        settings.rotate_bytes = 1024;
        let guard = init(settings, "test-service").unwrap();
        let padding = "x".repeat(1100);
        for seq in 0..5u8 {
            tracing::info!(event = "service.fixture", seq, %padding, "Wrote record");
        }
        tracing::info!(event = "service.fixture", seq = 5, "Wrote final record");
        drop(guard);

        let contents = fs::read_to_string(&file).unwrap();
        let record: serde_json::Value = serde_json::from_str(contents.trim()).unwrap();
        assert_eq!(record["event"], "service.fixture");
        assert_eq!(record["seq"], 5);
        assert_eq!(record["service"], "test-service");
        assert!(record["time"].as_str().unwrap().ends_with('Z'));

        let archives: Vec<_> = fs::read_dir(directory.path())
            .unwrap()
            .map(|entry| entry.unwrap().file_name().into_string().unwrap())
            .filter(|name| name != "service.log")
            .collect();
        assert_eq!(archives.len(), 2);
        assert!(archives.iter().all(|name| name.contains("Z.gz")));
    }
}
