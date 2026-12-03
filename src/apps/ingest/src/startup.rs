//! Ingest 启动角色、预检入口及共享退出信号。

mod archive;
mod receive;

pub(super) use self::{
    archive::{check_store_config, store_events},
    receive::{check_config, serve},
};

async fn shutdown() {
    #[cfg(unix)]
    {
        if let Ok(mut sigterm) =
            tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        {
            tokio::select! {
                _ = sigterm.recv() => {},
                _ = tokio::signal::ctrl_c() => {},
            }
            return;
        }
    }
    let _ = tokio::signal::ctrl_c().await;
}

#[cfg(test)]
mod tests {
    use spx_ingest::config::Config;

    use super::{check_config, check_store_config};

    fn receive_config(yaml: &str, replacement: &str) -> Config {
        let template = include_str!("../config.yaml")
            .replace(
                "${SPX_INGEST_IAM_TOKEN-}",
                "fixture-iam-token-0123456789abcdef",
            )
            .replace(yaml, replacement);
        spx_config::load(None, &template).unwrap()
    }

    #[test]
    fn check_config_checks_runtime_receive_budget_before_connecting() {
        let config = receive_config("${SPX_INGEST_MAX_IN_FLIGHT_BYTES-67108864}", "128");
        assert!(check_config(&config).is_err());
    }

    #[test]
    fn check_config_rejects_a_syslog_frame_larger_than_the_pipeline_budget() {
        let template = include_str!("../config.yaml")
            .replace(
                "${SPX_INGEST_IAM_TOKEN-}",
                "fixture-iam-token-0123456789abcdef",
            )
            .replace("${SPX_INGEST_HTTP_MAX_BODY_BYTES-10485760}", "1048576")
            .replace("${SPX_INGEST_MAX_IN_FLIGHT_BYTES-67108864}", "1048576")
            .replace("${SPX_INGEST_SYSLOG_FRAME_MAX_BYTES-65536}", "4194304");
        let config: Config = spx_config::load(None, &template).unwrap();
        let error = check_config(&config).unwrap_err();
        assert!(error.to_string().contains("Syslog frame limit"));
    }

    #[test]
    fn check_config_accepts_the_same_default_shape_used_by_serve() {
        let config = receive_config("${SPX_INGEST_PORT-8082}", "8082");
        assert_eq!(check_config(&config).unwrap(), "127.0.0.1:8082");
        assert!(check_store_config(&config).is_ok());
    }
}
