use serde::Deserialize;
/// 配置进程 JSON 日志的输出位置和文件轮转。
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Config {
    level: String,
    stdout: String,
    file: String,
    max_size_mb: String,
    max_backups: String,
    max_age_days: String,
    compress: String,
}

/// 启动时解析后的日志配置。文件路径为空时不启用文件输出。
pub struct Settings {
    /// 最低日志级别。
    pub level: tracing::Level,
    /// 是否输出到标准输出。
    pub stdout: bool,
    /// 主进程日志路径。
    pub file: Option<std::path::PathBuf>,
    /// 触发轮转的目标大小，单位字节。
    pub rotate_bytes: usize,
    /// 每个进程保留的归档文件数。
    pub max_backups: usize,
    /// 归档日志的最大保留天数。
    pub max_age_days: i64,
    /// 是否将轮转文件压缩为 gzip。
    pub compress: bool,
}

impl Config {
    /// 校验日志级别、输出位置和轮转参数。离线预检不创建文件。
    pub fn settings(&self) -> Result<Settings, spx_config::Error> {
        let level = match self.level.to_ascii_lowercase().as_str() {
            "debug" => tracing::Level::DEBUG,
            "info" => tracing::Level::INFO,
            "warn" => tracing::Level::WARN,
            "error" => tracing::Level::ERROR,
            _ => return Err(spx_config::Error::Setting("logging.level")),
        };
        let stdout: bool = self
            .stdout
            .parse()
            .map_err(|_| spx_config::Error::Setting("logging.stdout"))?;
        let file = (!self.file.is_empty()).then(|| std::path::PathBuf::from(&self.file));
        if !stdout && file.is_none() {
            return Err(spx_config::Error::Setting("logging.stdout or logging.file"));
        }
        let mut settings = Settings {
            level,
            stdout,
            file,
            rotate_bytes: 0,
            max_backups: 0,
            max_age_days: 0,
            compress: false,
        };
        if let Some(file) = &settings.file {
            if file.file_name().is_none() {
                return Err(spx_config::Error::Setting("logging.file"));
            }
            let number_in = |value: &str, max: usize, field| {
                value
                    .parse::<usize>()
                    .ok()
                    .filter(|value| (1..=max).contains(value))
                    .ok_or(spx_config::Error::Setting(field))
            };
            settings.rotate_bytes =
                number_in(&self.max_size_mb, 1024, "logging.max_size_mb")? * 1024 * 1024;
            settings.max_backups = number_in(&self.max_backups, 100, "logging.max_backups")?;
            settings.max_age_days =
                number_in(&self.max_age_days, 3650, "logging.max_age_days")? as i64;
            settings.compress = self
                .compress
                .parse()
                .map_err(|_| spx_config::Error::Setting("logging.compress"))?;
        }
        Ok(settings)
    }
}
