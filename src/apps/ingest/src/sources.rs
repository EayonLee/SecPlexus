//! 监控启用接入的配置版本和通道生命周期。

mod kafka;
mod syslog;

use std::{
    collections::{HashMap, HashSet},
    sync::Arc,
    time::Duration,
};

use tokio::{
    sync::{Semaphore, watch},
    task::JoinHandle,
    time::{Instant, timeout_at},
};
use uuid::Uuid;

use crate::{config::ExternalKafka, inputs::Receiver, repository::Repository};

type Failure = Box<dyn std::error::Error + Send + Sync>;
const SOURCE_STOP_TIMEOUT: Duration = Duration::from_secs(15);

struct Running {
    version: (i64, Uuid, i64),
    stop: watch::Sender<bool>,
    task: JoinHandle<()>,
}

/// 仅运行已启用的 Syslog 与外部 Kafka 接入。
pub struct Sources {
    /// Syslog 绑定地址。
    pub syslog_host: String,
    /// 接收的每条 Syslog 报文字节上限。
    pub frame_bytes: usize,
    /// 刷新已启用 Syslog 接入配置的周期。
    pub syslog_reload: Duration,
    /// 刷新已启用外部 Kafka 接入配置的周期。
    pub kafka_reload: Duration,
    /// 外部 broker 凭据目录。
    pub external_kafka: Arc<ExternalKafka>,
}

impl Sources {
    /// 按版本启停监听和消费者，并在关闭信号到达后回收通道。
    pub async fn run(
        self,
        repository: Repository,
        receiver: Receiver,
        stop: watch::Receiver<bool>,
    ) {
        tokio::join!(
            self.run_protocol(
                "syslog",
                self.syslog_reload,
                &repository,
                &receiver,
                stop.clone()
            ),
            self.run_protocol("kafka", self.kafka_reload, &repository, &receiver, stop),
        );
    }

    async fn run_protocol(
        &self,
        protocol: &'static str,
        reload: Duration,
        repository: &Repository,
        receiver: &Receiver,
        mut stop: watch::Receiver<bool>,
    ) {
        let mut tasks = HashMap::<Uuid, Running>::new();
        let mut timer = tokio::time::interval(reload);
        timer.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);
        let connections = Arc::new(Semaphore::new(256));
        let mut unavailable = false;
        loop {
            tokio::select! {
                _ = stop.changed() => break,
                _ = timer.tick() => {}
            }
            let inputs: Vec<_> = match repository.active_socket_inputs().await {
                Ok(inputs) => {
                    unavailable = false;
                    inputs
                        .into_iter()
                        .filter(|input| input.protocol == protocol)
                        .collect()
                }
                Err(_) => {
                    if !unavailable {
                        tracing::warn!(
                            event = "ingest.inputs.refresh_failed",
                            protocol,
                            "Could not refresh Ingest sources"
                        );
                    }
                    unavailable = true;
                    continue;
                }
            };
            let active: HashSet<_> = inputs.iter().map(|input| input.id).collect();
            let obsolete: Vec<_> = tasks
                .keys()
                .copied()
                .filter(|id| !active.contains(id))
                .collect();
            for id in obsolete {
                if let Some(task) = tasks.remove(&id) {
                    stop_source(id, task).await;
                }
            }
            for input in inputs {
                let id = input.id;
                let version = (input.revision, input.rule_id, input.rule_version);
                if tasks
                    .get(&id)
                    .is_some_and(|task| task.version == version && !task.task.is_finished())
                {
                    continue;
                }
                if let Some(task) = tasks.remove(&id) {
                    stop_source(id, task).await;
                }
                let (stop, halted) = watch::channel(false);
                let settings = (self.syslog_host.clone(), self.frame_bytes);
                let credentials = self.external_kafka.clone();
                let repo = repository.clone();
                let receive = receiver.clone();
                let connections = connections.clone();
                let task = tokio::spawn(async move {
                    let result = if input.protocol == "syslog" {
                        syslog::run(input, receive, &settings.0, settings.1, connections, halted)
                            .await
                    } else {
                        kafka::run(input, receive, repo, credentials, halted).await
                    };
                    if result.is_err() {
                        // Some provider errors embed connection details.
                        tracing::warn!(event="ingest.input.stopped", input_id = %id, "Could not run Ingest source");
                    }
                });
                tasks.insert(
                    id,
                    Running {
                        version,
                        stop,
                        task,
                    },
                );
            }
        }
        let deadline = Instant::now() + SOURCE_STOP_TIMEOUT;
        for task in tasks.values() {
            let _ = task.stop.send(true);
        }
        for (id, task) in tasks {
            wait_for_source(id, task.task, deadline).await;
        }
    }
}

async fn stop_source(id: Uuid, task: Running) {
    let _ = task.stop.send(true);
    wait_for_source(id, task.task, Instant::now() + SOURCE_STOP_TIMEOUT).await;
}

async fn wait_for_source(id: Uuid, mut task: JoinHandle<()>, deadline: Instant) {
    if timeout_at(deadline, &mut task).await.is_err() {
        tracing::warn!(
            event = "ingest.input.shutdown_timeout",
            input_id = %id,
            "Ingest source did not stop before the deadline"
        );
        task.abort();
        let _ = task.await;
    }
}

#[cfg(test)]
mod tests {
    use std::future::pending;

    use tokio::sync::oneshot;

    use super::*;

    #[tokio::test]
    async fn shutdown_wait_reaps_a_source_at_its_deadline() {
        let (start, running) = oneshot::channel();
        let (resource, closed) = oneshot::channel::<()>();
        let task = tokio::spawn(async move {
            let _resource = resource;
            start.send(()).unwrap();
            pending::<()>().await;
        });
        running.await.unwrap();
        wait_for_source(Uuid::new_v4(), task, Instant::now()).await;
        assert!(closed.await.is_err());
    }
}
