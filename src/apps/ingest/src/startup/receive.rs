//! 装配 HTTP、设备监听和观察任务并协调排空。

use std::{error::Error, num::NonZeroUsize, time::Duration};

use spx_ingest::{ParseLimits, config::Config, events::Catalog, repository::Repository};

use super::shutdown;

/// 两个运行入口使用相同的验证和原生连接选项，预检不建立外部连接。
struct ReceiveSettings {
    address: String,
    iam: spx_iam_client::Iam,
    http: spx_ingest::config::HttpLimits,
    workers: usize,
    max_in_flight: NonZeroUsize,
    sample_bytes: NonZeroUsize,
    frame_bytes: NonZeroUsize,
    syslog_host: String,
    syslog_reload: Duration,
    kafka_reload: Duration,
    redis: url::Url,
    kafka: rdkafka::ClientConfig,
    topics: spx_ingest::config::Topics,
    store: spx_ingest::repository::event_store::EventStore,
}

impl ReceiveSettings {
    fn load(config: &Config) -> Result<Self, Box<dyn Error>> {
        let sample_bytes = config.preview.sample_bytes()?;
        let frame_bytes = config
            .input
            .syslog
            .frame_max_bytes
            .parse::<NonZeroUsize>()
            .ok()
            .filter(|limit| limit.get() <= 4 * 1024 * 1024)
            .ok_or("Invalid Syslog frame limit")?;
        let mut http_limits = config.input.http.limits()?;
        let max_in_flight = config.pipeline.max_in_flight_bytes()?;
        if frame_bytes > max_in_flight {
            return Err("Syslog frame limit exceeds the Ingest input budget".into());
        }
        let body_slots = max_in_flight.get() / http_limits.body_bytes;
        http_limits.concurrency = http_limits.concurrency.min(
            NonZeroUsize::new(body_slots)
                .ok_or("HTTP body limit exceeds the Ingest input budget")?,
        );

        let syslog_host = if config.input.syslog.host.is_empty() {
            config.app.host.clone()
        } else {
            config.input.syslog.host.clone()
        };
        let syslog_reload = spx_ingest::config::duration(
            &config.input.syslog.reload_interval,
            "input.syslog.reload_interval",
        )?;
        let kafka_reload = spx_ingest::config::duration(
            &config.input.kafka.reload_interval,
            "input.kafka.reload_interval",
        )?;
        spx_config::address(&syslog_host, "1")?;
        config.input.kafka.validate_credentials()?;
        config.postgresql.options()?;
        Ok(Self {
            address: config.app.address()?,
            iam: config.iam.client()?,
            http: http_limits,
            workers: config.pipeline.workers()?,
            max_in_flight,
            sample_bytes,
            frame_bytes,
            syslog_host,
            syslog_reload,
            kafka_reload,
            redis: config.redis.uri()?,
            kafka: config.kafka.client()?,
            topics: config.kafka.topics()?,
            store: config.clickhouse.store()?,
        })
    }
}

pub(crate) fn check_config(config: &Config) -> Result<String, Box<dyn Error>> {
    Ok(ReceiveSettings::load(config)?.address)
}

pub(crate) async fn serve(config: Config) -> Result<(), Box<dyn Error>> {
    let settings = ReceiveSettings::load(&config)?;
    use spx_iam_client::permissions::{
        IAM_AUDIT_WRITE, INGEST_EVENTS_DOWNLOAD_RAW, INGEST_EVENTS_READ, INGEST_EVENTS_READ_RAW,
        INGEST_INPUT_READ, INGEST_INPUT_WRITE, INGEST_PARSING_RULE_READ, INGEST_PARSING_RULE_WRITE,
    };
    settings
        .iam
        .validate_actions(&[
            IAM_AUDIT_WRITE,
            INGEST_EVENTS_READ,
            INGEST_EVENTS_READ_RAW,
            INGEST_EVENTS_DOWNLOAD_RAW,
            INGEST_INPUT_READ,
            INGEST_INPUT_WRITE,
            INGEST_PARSING_RULE_READ,
            INGEST_PARSING_RULE_WRITE,
        ])
        .await?;
    let repository = Repository::new(config.postgresql.pool().await?);
    repository.check().await?;
    settings.store.check_schema().await?;
    settings.store.check_read_permissions().await?;
    let observation = spx_ingest::observation::Observation::connect(settings.redis.as_str())
        .await
        .map_err(|_| "Could not connect to Ingest Redis")?;
    let receiver = spx_ingest::inputs::Receiver::new(
        &settings.kafka,
        &settings.topics.events,
        &settings.topics.failures,
        Catalog::embedded()?,
        ParseLimits::for_message_limit(
            NonZeroUsize::new(settings.http.body_bytes)
                .unwrap()
                .max(settings.frame_bytes),
        ),
        spx_ingest::inputs::ExecutionCapacity {
            workers: settings.workers,
            bytes: settings.max_in_flight,
        },
        observation.clone(),
    )?
    .with_source_records(&settings.topics.source_records);
    let source_archive = spx_ingest::kafka::source_archive::SourceArchive::new(
        &settings.kafka,
        &settings.topics.source_records,
        &settings.topics.source_store_group,
    )?;
    let state = spx_ingest::api::StateData::new(
        repository.clone(),
        settings.store,
        settings.iam.clone(),
        Catalog::embedded()?,
        receiver.clone(),
        spx_ingest::api::ApiLimits {
            sample_bytes: settings.sample_bytes,
            http: settings.http,
        },
        observation.clone(),
    )
    .with_source_archive(source_archive);
    let sources = spx_ingest::sources::Sources {
        syslog_host: settings.syslog_host,
        frame_bytes: settings.frame_bytes.get(),
        syslog_reload: settings.syslog_reload,
        kafka_reload: settings.kafka_reload,
        external_kafka: std::sync::Arc::new(config.input.kafka),
    };
    let (stop, stopped) = tokio::sync::watch::channel(false);
    let listener = tokio::net::TcpListener::bind(settings.address).await?;
    let sources = tokio::spawn(sources.run(repository.clone(), receiver, stopped));
    let audit = tokio::spawn(spx_ingest::audit_delivery::deliver_audit(
        repository,
        settings.iam,
    ));
    let traffic = tokio::spawn(flush_observation(observation.clone()));
    tracing::info!(event = "ingest.starting", "Starting Ingest service");
    let served = axum::serve(listener, spx_ingest::api::router(state))
        .with_graceful_shutdown(async move {
            shutdown().await;
            let _ = stop.send(true);
        })
        .await;
    audit.abort();
    traffic.abort();
    let _ = traffic.await;
    sources.await?;
    let _ = observation.flush().await;
    served?;
    Ok(())
}

async fn flush_observation(observation: spx_ingest::observation::Observation) {
    let mut timer = tokio::time::interval(Duration::from_secs(5));
    timer.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);
    let mut failed = false;
    loop {
        timer.tick().await;
        let flushed = observation.flush().await;
        if !flushed && !failed {
            tracing::warn!(
                event = "ingest.observation.flush_failed",
                "Could not flush Ingest traffic statistics"
            );
        }
        failed = !flushed;
    }
}
