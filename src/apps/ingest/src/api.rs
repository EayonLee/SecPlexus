//! HTTP 路由、依赖装配及通用 Tower 观测层。

mod auth;
mod device_events;
mod events;
mod inputs;
mod parsing_rules;
mod response;

use std::{num::NonZeroUsize, sync::Arc, time::Instant};

use axum::{
    Router,
    body::Body,
    extract::{DefaultBodyLimit, MatchedPath, State},
    http::{Request, StatusCode},
    middleware::{self, Next},
    response::Response,
    routing::{get, post},
};
use spx_iam_client::Iam;
use tokio::sync::Semaphore;
use tower_http::request_id::{MakeRequestUuid, PropagateRequestIdLayer, SetRequestIdLayer};

use self::response::{ApiError, render_problem};

use crate::{
    ParseLimits, config::HttpLimits, events::Catalog, inputs::Receiver, observation::Observation,
    repository::Repository, repository::event_store::EventStore,
};

const PREVIEW_BYTES: usize = 4 * 1024 * 1024;

#[derive(Clone)]
/// 组装完成的 HTTP 服务依赖。昂贵的连接和执行资源由所有请求共享。
pub struct StateData {
    repository: Repository,
    store: EventStore,
    iam: Iam,
    catalog: Arc<Catalog>,
    preview_slots: Arc<Semaphore>,
    source_archive: Option<crate::kafka::source_archive::SourceArchive>,
    limits: ParseLimits,
    receiver: Receiver,
    http_body_bytes: usize,
    http_slots: Arc<Semaphore>,
    request_rate: f64,
    burst: u32,
    observation: Observation,
}

/// HTTP 设备接收及管理样例各自的资源上限。
pub struct ApiLimits {
    /// 单条管理样例的 UTF-8 字节上限。
    pub sample_bytes: NonZeroUsize,
    /// 设备推送的请求大小、并发和速率配置。
    pub http: HttpLimits,
}

impl StateData {
    /// 为 API 装配已建立的依赖和有界执行资源。
    pub fn new(
        repository: Repository,
        store: EventStore,
        iam: Iam,
        catalog: Catalog,
        receiver: Receiver,
        limits: ApiLimits,
        observation: Observation,
    ) -> Self {
        Self {
            repository,
            store,
            iam,
            catalog: Arc::new(catalog),
            preview_slots: Arc::new(Semaphore::new(2)),
            source_archive: None,
            limits: ParseLimits::for_message_limit(limits.sample_bytes),
            receiver,
            http_body_bytes: limits.http.body_bytes,
            http_slots: Arc::new(Semaphore::new(limits.http.concurrency.get())),
            request_rate: limits.http.rate,
            burst: limits.http.burst,
            observation,
        }
    }
    /// 查询独立原文归档组的位置，判断已确认的来源是否仍在等待落库。
    pub fn with_source_archive(
        mut self,
        source: crate::kafka::source_archive::SourceArchive,
    ) -> Self {
        self.source_archive = Some(source);
        self
    }
}

/// 构建由一个监听器服务的管理、设备及就绪路由。
pub fn router(state: StateData) -> Router {
    let management = parsing_rules::routes(state.iam.clone())
        .merge(events::routes(state.iam.clone()))
        .merge(inputs::routes(state.iam.clone()));
    Router::new()
        .route("/health/ready", get(ready))
        .nest(
            "/api/v1/ingest",
            management.route("/events/{id}", post(device_events::receive_http)),
        )
        .layer(DefaultBodyLimit::max(PREVIEW_BYTES))
        .layer(middleware::from_fn(render_problem))
        .layer(PropagateRequestIdLayer::x_request_id())
        .layer(middleware::from_fn(log_completion))
        .layer(SetRequestIdLayer::x_request_id(MakeRequestUuid))
        .layer(middleware::from_fn(spx_http::axum::validate_request_id))
        .with_state(state)
}

async fn log_completion(request: Request<Body>, next: Next) -> Response {
    if request.uri().path() == "/health/ready" {
        return next.run(request).await;
    }
    let request_id = spx_http::axum::request_id(&request);
    let method = request.method().clone();
    let route = request.extensions().get::<MatchedPath>().cloned();
    let start = Instant::now();
    let response = next.run(request).await;
    tracing::info!(
        event = "ingest.http.completed",
        %request_id,
        %method,
        route = route.as_ref().map_or("unmatched", MatchedPath::as_str),
        status = response.status().as_u16(),
        duration_ms = start.elapsed().as_millis() as u64,
        "Handled request"
    );
    response
}

async fn ready(State(state): State<StateData>) -> Result<StatusCode, ApiError> {
    state
        .repository
        .check()
        .await
        .map_err(|_| ApiError::Unavailable)?;
    if state.observation.ping().await {
        Ok(StatusCode::NO_CONTENT)
    } else {
        Err(ApiError::Unavailable)
    }
}

fn default_page_size() -> u16 {
    20
}
