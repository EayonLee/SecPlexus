//! 装配归档角色，在批次边界检查关停和 ClickHouse 结构。

use axum::{Json, Router, extract::State, http::StatusCode, routing::get};
use std::{
    error::Error,
    net::Ipv4Addr,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    time::Duration,
};

use spx_ingest::{
    archive::{Archive, ArchiveError},
    config::Config,
    events::Catalog,
};

use super::shutdown;

struct StoreSettings {
    store: spx_ingest::repository::event_store::EventStore,
    kafka: rdkafka::ClientConfig,
    topics: spx_ingest::config::Topics,
    limits: spx_ingest::archive::ArchiveLimits,
    check_interval: Duration,
    health_port: u16,
}

impl StoreSettings {
    fn load(config: &Config) -> Result<Self, Box<dyn Error>> {
        Ok(Self {
            store: config.clickhouse.store()?,
            kafka: config.kafka.client()?,
            topics: config.kafka.topics()?,
            limits: config.events.limits()?,
            check_interval: config.events.check_interval()?,
            health_port: config.events.health_port()?,
        })
    }
}

pub(crate) fn check_store_config(config: &Config) -> Result<(), Box<dyn Error>> {
    StoreSettings::load(config)?;
    Ok(())
}

pub(crate) async fn store_events(config: Config) -> Result<(), Box<dyn Error>> {
    let settings = StoreSettings::load(&config)?;
    let catalog = Arc::new(Catalog::embedded()?);
    let health_listener =
        tokio::net::TcpListener::bind((Ipv4Addr::LOCALHOST, settings.health_port)).await?;
    let health = Arc::new(ArchiveHealth::default());
    let (stop, stopping) = tokio::sync::watch::channel(false);
    let signals = tokio::spawn(async move {
        shutdown().await;
        let _ = stop.send(true);
    });
    tracing::info!(
        event = "ingest.events.store_starting",
        health_port = health_listener.local_addr()?.port(),
        "Starting event storage"
    );
    let mut stop_probe = stopping.clone();
    let probe = axum::serve(
        health_listener,
        Router::new()
            .route("/health/ready", get(archive_ready))
            .with_state(health.clone()),
    )
    .with_graceful_shutdown(async move {
        if !*stop_probe.borrow() {
            let _ = stop_probe.changed().await;
        }
    });
    let ((), (), served) = tokio::join!(
        run_lane(
            &settings,
            &catalog,
            ArchiveLane::Events,
            &health.events,
            stopping.clone()
        ),
        run_lane(
            &settings,
            &catalog,
            ArchiveLane::SourceRecords,
            &health.source_records,
            stopping
        ),
        async { probe.await },
    );
    served?;
    signals.abort();
    tracing::info!(
        event = "ingest.events.store_stopped",
        "Stopped event storage"
    );
    Ok(())
}

#[derive(Default)]
struct ArchiveHealth {
    events: AtomicBool,
    source_records: AtomicBool,
}

async fn archive_ready(
    State(health): State<Arc<ArchiveHealth>>,
) -> (StatusCode, Json<serde_json::Value>) {
    let events = health.events.load(Ordering::Relaxed);
    let source_records = health.source_records.load(Ordering::Relaxed);
    let status = if events && source_records {
        StatusCode::OK
    } else {
        StatusCode::SERVICE_UNAVAILABLE
    };
    (
        status,
        Json(serde_json::json!({"events": events, "source_records": source_records})),
    )
}

#[derive(Clone, Copy, Debug)]
enum ArchiveLane {
    Events,
    SourceRecords,
}

impl ArchiveLane {
    async fn check(self, settings: &StoreSettings) -> Result<(), ArchiveError> {
        match self {
            Self::Events => {
                settings.store.check_event_schema().await?;
                settings.store.check_permissions().await?;
            }
            Self::SourceRecords => {
                settings.store.check_source_schema().await?;
                settings.store.check_source_permissions().await?;
            }
        }
        Ok(())
    }
}

async fn run_lane(
    settings: &StoreSettings,
    catalog: &Arc<Catalog>,
    lane: ArchiveLane,
    ready: &AtomicBool,
    mut stop: tokio::sync::watch::Receiver<bool>,
) {
    let mut failed = false;
    while !*stop.borrow() {
        let result = async {
            lane.check(settings).await?;
            let (topic, group) = match lane {
                ArchiveLane::Events => (&settings.topics.events, &settings.topics.store_group),
                ArchiveLane::SourceRecords => (
                    &settings.topics.source_records,
                    &settings.topics.source_store_group,
                ),
            };
            // A batch error may have advanced the local fetch position. Rejoin from broker commits.
            let mut archive = Archive::connect(
                &settings.kafka,
                topic,
                &settings.topics.failures,
                group,
                settings.store.clone(),
                catalog.clone(),
                settings.limits,
            )?;
            let mut next_check = tokio::time::Instant::now() + settings.check_interval;
            while !*stop.borrow() {
                match lane {
                    ArchiveLane::Events => archive.run_batch().await?,
                    ArchiveLane::SourceRecords => archive.run_source_batch().await?,
                };
                let joined = archive.joined_group();
                ready.store(joined, Ordering::Relaxed);
                if failed && joined {
                    tracing::info!(
                        event = "ingest.archive.recovered",
                        ?lane,
                        "Archive lane recovered"
                    );
                    failed = false;
                }
                if tokio::time::Instant::now() >= next_check {
                    lane.check(settings).await?;
                    next_check = tokio::time::Instant::now() + settings.check_interval;
                }
            }
            Ok::<(), ArchiveError>(())
        }
        .await;
        ready.store(false, Ordering::Relaxed);
        match result {
            Ok(()) => return,
            Err(error) if !failed => {
                tracing::warn!(event = "ingest.archive.failed", ?lane, %error, "Could not archive records");
                failed = true;
            }
            Err(_) => {}
        }
        tokio::select! {
            _ = stop.changed() => {},
            _ = tokio::time::sleep(Duration::from_secs(5)) => {},
        }
    }
}
