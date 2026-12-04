//! SecPlexus YAML 和环境变量的公共加载规则。
#![deny(missing_docs)]

use std::{env, fs, io::Read as _, net::IpAddr, path::Path, time::Duration};

use serde::de::DeserializeOwned;
use thiserror::Error;
use url::Host;
use yaml_serde::Value;

/// 公开配置错误只描述阶段和字段。原始 YAML 可能含有凭据。
#[derive(Debug, Error)]
pub enum Error {
    /// 无法读取明确指定的配置文件。
    #[error("Could not read service configuration")]
    Read(#[from] std::io::Error),
    /// 配置超过可读取的 64 KiB 上限。
    #[error("Service configuration exceeds 64 KiB")]
    TooLarge,
    /// YAML 或目标字段类型错误。解析器诊断可能含原值，不能带过配置边界。
    #[error("Invalid service configuration syntax")]
    Syntax,
    /// 环境变量表达式或编码无法解释。
    #[error("Invalid configuration environment variable")]
    Environment,
    /// 字段的值超出公共约定。
    #[error("Invalid setting {0}")]
    Setting(&'static str),
}

/// 读取指定的 YAML 文件或使用内置模板，并绑定服务拥有的配置类型。
///
/// Yaml 先解析成节点，再展开标量值。环境变量中的换行和冒号不会改变配置结构。
pub fn load<T: DeserializeOwned>(path: Option<&Path>, embedded: &str) -> Result<T, Error> {
    const MAX_CONFIG_BYTES: usize = 64 * 1024;
    let mut external = String::new();
    let raw = match path {
        Some(path) => {
            fs::File::open(path)?
                .take(MAX_CONFIG_BYTES as u64 + 1)
                .read_to_string(&mut external)?;
            &external
        }
        None => embedded,
    };
    if raw.len() > MAX_CONFIG_BYTES {
        return Err(Error::TooLarge);
    }
    let mut value: Value = yaml_serde::from_str(raw).map_err(|_| Error::Syntax)?;
    expand(&mut value, &|key| match env::var(key) {
        Ok(value) => Ok(Some(value)),
        Err(env::VarError::NotPresent) => Ok(None),
        Err(env::VarError::NotUnicode(_)) => Err(Error::Environment),
    })?;
    yaml_serde::from_value(value).map_err(|_| Error::Syntax)
}

/// 验证主机和端口，返回包含 IPv6 方括号的监听地址。
pub fn address(host: &str, port: &str) -> Result<String, Error> {
    let port = port
        .parse::<u16>()
        .ok()
        .filter(|port| *port > 0)
        .ok_or(Error::Setting("port"))?;
    let host = if let Ok(IpAddr::V6(ip)) = host.parse() {
        format!("[{ip}]")
    } else {
        Host::parse(host)
            .map_err(|_| Error::Setting("host"))?
            .to_string()
    };
    Ok(format!("{host}:{port}"))
}

/// 读取 1 秒至 1 天的配置间隔，当前支持秒和分钟。
pub fn duration(value: &str, field: &'static str) -> Result<Duration, Error> {
    let seconds = if let Some(minutes) = value.strip_suffix('m') {
        minutes
            .parse::<u64>()
            .ok()
            .and_then(|value| value.checked_mul(60))
    } else {
        value
            .strip_suffix('s')
            .and_then(|seconds| seconds.parse().ok())
    };
    seconds
        .filter(|value| (1..=86400).contains(value))
        .map(Duration::from_secs)
        .ok_or(Error::Setting(field))
}

fn expand(
    value: &mut Value,
    env: &impl Fn(&str) -> Result<Option<String>, Error>,
) -> Result<(), Error> {
    match value {
        Value::String(text) if text.starts_with("${") => {
            let expression = text
                .strip_prefix("${")
                .and_then(|value| value.strip_suffix('}'))
                .ok_or(Error::Environment)?;
            let (key, default) = expression.split_once('-').ok_or(Error::Environment)?;
            let use_default_when_empty = key.ends_with(':');
            let key = key.strip_suffix(':').unwrap_or(key);
            if !key.starts_with("SPX_")
                || !key
                    .bytes()
                    .all(|byte| byte.is_ascii_uppercase() || byte.is_ascii_digit() || byte == b'_')
            {
                return Err(Error::Environment);
            }
            *text = env(key)?
                .filter(|value| !use_default_when_empty || !value.is_empty())
                .unwrap_or_else(|| default.to_owned());
        }
        Value::Mapping(map) => {
            for item in map.values_mut() {
                expand(item, env)?;
            }
        }
        Value::Sequence(items) => {
            for item in items {
                expand(item, env)?;
            }
        }
        _ => {}
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[derive(serde::Deserialize)]
    struct Fixture {
        template: String,
        environment: std::collections::BTreeMap<String, String>,
        expected: Value,
    }

    #[test]
    fn configuration_errors_do_not_expose_scalar_values() {
        let error =
            load::<std::collections::BTreeMap<String, u16>>(None, "port: sample-private-value")
                .unwrap_err();
        assert!(!format!("{error:?}").contains("sample-private-value"));
        assert!(!error.to_string().contains("sample-private-value"));
    }

    #[test]
    fn scalar_expansion_preserves_empty_values_and_yaml_structure() {
        let fixture: Fixture = serde_json::from_str(include_str!(
            "../../../contracts/config-expansion.fixture.json"
        ))
        .unwrap();
        let mut value: Value = yaml_serde::from_str(&fixture.template).unwrap();
        expand(&mut value, &|key| Ok(fixture.environment.get(key).cloned())).unwrap();
        assert_eq!(value, fixture.expected);
    }
}
