//! 编译程序及阻塞任务资源由实时接入共用，管理预览单独限流。

use std::sync::Arc;

use moka::future::Cache;
use tokio::sync::{OwnedSemaphorePermit, Semaphore};
use uuid::Uuid;

use super::receive::{ExecutionCapacity, ReceiveError};
use crate::{
    ParseLimits,
    events::Catalog,
    parsing_rules::{CompiledRule, RuleDefinition},
};

const PROGRAM_CACHE_ENTRIES: u64 = 128;

#[derive(Clone)]
pub(super) struct RuleExecution {
    limits: ParseLimits,
    programs: Cache<(Uuid, i64), Arc<CompiledRule>>,
    workers: Arc<Semaphore>,
    input_bytes: Arc<Semaphore>,
    max_input_bytes: usize,
}

impl RuleExecution {
    pub(super) fn new(limits: ParseLimits, capacity: ExecutionCapacity) -> Self {
        Self {
            limits,
            programs: Cache::new(PROGRAM_CACHE_ENTRIES),
            workers: Arc::new(Semaphore::new(capacity.workers.max(1))),
            input_bytes: Arc::new(Semaphore::new(capacity.bytes.get())),
            max_input_bytes: capacity.bytes.get(),
        }
    }

    /// 固定上限与当前可用配额分开判断，避免永久超限的 Kafka 位点被当作瞬时拥堵。
    pub(super) fn max_input_bytes(&self) -> usize {
        self.max_input_bytes
    }

    pub(super) fn reserve_message(
        &self,
        size: usize,
    ) -> Result<OwnedSemaphorePermit, ReceiveError> {
        let size = u32::try_from(size).map_err(|_| ReceiveError::Busy)?;
        self.input_bytes
            .clone()
            .try_acquire_many_owned(size)
            .map_err(|_| ReceiveError::Busy)
    }

    pub(super) async fn program(
        &self,
        key: (Uuid, i64),
        definition: &RuleDefinition,
        catalog: &Arc<Catalog>,
    ) -> Result<Arc<CompiledRule>, ReceiveError> {
        // A rule version is immutable, including when Kafka replays an earlier snapshot.
        self.programs
            .try_get_with(key, async {
                let definition = definition.clone();
                let catalog = catalog.clone();
                let limits = self.limits;
                self.run_blocking(move || CompiledRule::compile(&definition, &catalog, limits))
                    .await?
                    .map(Arc::new)
                    .map_err(|_| ReceiveError::Rules)
            })
            .await
            .map_err(|error| *error)
    }

    pub(super) async fn parse<T: Send + 'static>(
        &self,
        bytes: OwnedSemaphorePermit,
        work: impl FnOnce() -> T + Send + 'static,
    ) -> Result<T, ReceiveError> {
        self.run_blocking(move || {
            // Cancelling the await cannot stop a running blocking task.
            let _bytes = bytes;
            work()
        })
        .await
    }

    async fn run_blocking<T: Send + 'static>(
        &self,
        work: impl FnOnce() -> T + Send + 'static,
    ) -> Result<T, ReceiveError> {
        let permit = self
            .workers
            .clone()
            .try_acquire_owned()
            .map_err(|_| ReceiveError::Busy)?;
        tokio::task::spawn_blocking(move || {
            let _permit = permit;
            work()
        })
        .await
        .map_err(|error| {
            if error.is_panic() {
                tracing::error!(event = "ingest.engine_panic", "Ingest rule worker failed");
            }
            ReceiveError::Rules
        })
    }
}

#[cfg(test)]
mod tests {
    use std::{num::NonZeroUsize, time::Duration};

    use tokio::sync::oneshot;

    use super::*;

    fn definition(source: &str) -> RuleDefinition {
        serde_json::from_value(serde_json::json!({
            "parser": {"type":"vrl", "source":source},
            "event_contract_version": "v1", "output_mappings": []
        }))
        .unwrap()
    }

    fn catalog() -> Arc<Catalog> {
        Arc::new(Catalog::embedded().unwrap())
    }

    fn execution() -> RuleExecution {
        let bytes = NonZeroUsize::new(4).unwrap();
        RuleExecution::new(
            ParseLimits::for_message_limit(bytes),
            ExecutionCapacity { workers: 1, bytes },
        )
    }

    #[tokio::test]
    async fn cold_requests_share_one_program_and_versions_are_independent() {
        let execution = execution();
        let id = Uuid::new_v4();
        let first = (id, 1);
        let valid = definition(". = {}");
        let catalog = catalog();
        let (one, two) = tokio::join!(
            execution.program(first, &valid, &catalog),
            execution.program(first, &valid, &catalog)
        );
        let one = one.unwrap();
        assert!(Arc::ptr_eq(&one, &two.unwrap()));
        let second = (id, 2);
        assert!(
            execution
                .program(second, &definition(". ="), &catalog)
                .await
                .is_err()
        );
        let next = execution.program(second, &valid, &catalog).await.unwrap();
        assert!(!Arc::ptr_eq(&one, &next));
    }

    #[tokio::test]
    async fn cancelling_the_caller_preserves_the_running_tasks_budgets() {
        let execution = execution();
        let bytes = execution.reserve_message(4).unwrap();
        let (started, running) = oneshot::channel();
        let (finished, release) = std::sync::mpsc::channel();
        let work = tokio::spawn({
            let execution = execution.clone();
            async move {
                execution
                    .parse(bytes, move || {
                        started.send(()).unwrap();
                        release.recv_timeout(Duration::from_secs(5)).unwrap();
                    })
                    .await
            }
        });
        running.await.unwrap();
        work.abort();
        assert!(work.await.unwrap_err().is_cancelled());
        let bytes_still_reserved = execution.reserve_message(4).is_err();
        let worker_still_reserved = matches!(
            execution
                .program((Uuid::new_v4(), 1), &definition(". = {}"), &catalog())
                .await,
            Err(ReceiveError::Busy)
        );
        finished.send(()).unwrap();
        assert!(bytes_still_reserved);
        assert!(worker_still_reserved);
    }
}
