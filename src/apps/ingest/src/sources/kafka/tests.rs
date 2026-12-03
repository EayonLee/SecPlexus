//! 外部 Kafka 接入真实发布、位点确认和原文重试的组件测试。

use std::{num::NonZeroUsize, str::FromStr};

use chrono::Utc;
use rdkafka::{
    ClientConfig,
    admin::{AdminClient, AdminOptions, NewTopic, TopicReplication},
    producer::{FutureProducer, FutureRecord},
};
use serde_json::{Value, json};
use sqlx::{Connection, PgConnection, PgPool, postgres::PgConnectOptions};
use uuid::Uuid;

use super::*;
use crate::{ParseLimits, events::Catalog, inputs::ExecutionCapacity, observation::Observation};

#[tokio::test]
#[ignore = "requires isolated PostgreSQL, Kafka and Redis endpoints"]
async fn freezes_local_receive_time_across_unconfirmed_kafka_delivery() {
    let suffix = Uuid::new_v4().simple().to_string();
    let database = format!("spx_kafka_{suffix}");
    let inbound = format!("spx-test-inbound-{suffix}");
    let events = format!("spx-test-inbound-events-{suffix}");
    let sources = format!("spx-test-inbound-sources-{suffix}");
    let diagnostics = format!("spx-test-inbound-diagnostics-{suffix}");
    let input_id = Uuid::new_v4();
    let group = format!("secplexus-ingest-{input_id}");
    let inspect_group = format!("spx-test-inbound-check-{suffix}");
    let failure_group = format!("spx-test-diagnostic-check-{suffix}");
    let event_group = format!("spx-test-replayed-event-{suffix}");
    let brokers = std::env::var("SPX_TEST_KAFKA_BROKERS").unwrap();
    let redis = std::env::var("SPX_TEST_REDIS_URL").unwrap();
    let pg =
        PgConnectOptions::from_str(&std::env::var("SPX_TEST_POSTGRESQL_URL").unwrap()).unwrap();
    let mut pg_admin = PgConnection::connect_with(&pg).await.unwrap();
    let mut kafka = ClientConfig::new();
    kafka.set("bootstrap.servers", &brokers);
    let admin: AdminClient<_> = kafka.create().unwrap();
    let options = AdminOptions::new().request_timeout(Some(Duration::from_secs(10)));
    sqlx::query(sqlx::AssertSqlSafe(format!("CREATE DATABASE {database}")))
        .execute(&mut pg_admin)
        .await
        .unwrap();

    let result = async {
        // No event topic on the first attempt. The source record is published, but the
        // normalized event cannot be confirmed and the external offset stays uncommitted.
        for status in admin.create_topics(
            [
                NewTopic::new(&inbound, 2, TopicReplication::Fixed(1)),
                NewTopic::new(&sources, 1, TopicReplication::Fixed(1)),
                NewTopic::new(&diagnostics, 1, TopicReplication::Fixed(1)),
            ].iter(),
            &options,
        ).await? {
            status.map_err(|(_, code)| code)?;
        }
        let pool = PgPool::connect_with(pg.database(&database)).await?;
        let repository = Repository::new(pool.clone());
        repository.migrate().await?;
        let rule = Uuid::new_v4();
        repository.create_rule(rule, &crate::repository::NewRule {
            name: "Kafka receive integration".into(),
            vendor_name: "Fixture".into(),
            product_name: "Source".into(),
            description: None,
            definition: serde_json::from_value(json!({
                "parser":{"type":"vrl","source":". = {\"fields\":parse_json!(.message)}"},
                "event_contract_version":"v1",
                "output_mappings":[{"class_uid":4001,"fields":[
                    {"target_path":"time","default":{"type":"received_at"}},
                    {"target_path":"activity_id","default":{"type":"integer","value":"6"}},
                    {"target_path":"severity_id","default":{"type":"integer","value":"0"}},
                    {"target_path":"src_endpoint.ip","source_path":"/ip"}
                ]}]
            }))?,
            samples: vec![r#"{"ip":"192.0.2.50"}"#.into()],
        }, &json!({"action":"ingest.parsing_rule.write","request_id":Uuid::new_v4()})).await?;
        sqlx::query("INSERT INTO ingest.inputs (id, name, protocol, parsing_rule_id, configuration, enabled)
            VALUES ($1, 'Kafka receive fixture', 'kafka', $2, $3, true)")
            .bind(input_id).bind(rule).bind(json!({
                "brokers":brokers.split(',').collect::<Vec<_>>(), "topic":inbound, "start_position":"earliest",
                "raw_retention":{"enabled":true,"days":1,"max_bytes":512}
            }))
            .execute(&pool).await?;

        let observation = Observation::connect(&redis).await?;
        let cap = NonZeroUsize::new(65_536).unwrap();
        let receiver = Receiver::new(
            &kafka, &events, &diagnostics, Catalog::embedded()?, ParseLimits::for_message_limit(cap),
            ExecutionCapacity { workers: 1, bytes: cap }, observation,
        )?.with_source_records(&sources);
        let external: Arc<ExternalKafka> = Arc::new(serde_json::from_value(json!({
            "reload_interval": "1s", "credentials": {},
        }))?);
        let producer: FutureProducer = kafka.create()?;
        let first_arrival = Utc::now().timestamp_millis();
        let day = 86_400_000;
        producer.send(
            FutureRecord::<str, str>::to(&inbound).partition(0).payload(r#"{"ip":"192.0.2.50"}"#).timestamp(first_arrival - 3 * day),
            Duration::from_secs(5),
        ).await.map_err(|(error, _)| error)?;

        let raw_reader: StreamConsumer = kafka.clone()
            .set("group.id", &inspect_group)
            .set("auto.offset.reset", "earliest")
            .create()?;
        raw_reader.subscribe(&[&sources])?;
        let group_reader: Arc<StreamConsumer> = Arc::new(kafka.clone().set("group.id", &group).create()?);
        let confirmed = async |partition| -> Result<Option<i64>, Failure> {
            let reader = group_reader.clone();
            let topic = inbound.clone();
            Ok(tokio::task::spawn_blocking(move || {
                let mut request = TopicPartitionList::new();
                request.add_partition(&topic, partition);
                let offsets = reader.committed_offsets(request, Duration::from_secs(5))?;
                let position = offsets.find_partition(&topic, partition).and_then(|entry| {
                    if let Offset::Offset(next) = entry.offset() { Some(next) } else { None }
                });
                Ok::<_, rdkafka::error::KafkaError>(position)
            }).await??)
        };
        let read_raw = async || -> Result<Value, Failure> {
            let message = tokio::time::timeout(Duration::from_secs(20), raw_reader.recv()).await??;
            Ok(serde_json::from_slice(message.payload().ok_or("Missing original record")?)?)
        };
        let (stop, until) = watch::channel(false);
        let input = repository.active_socket_inputs().await?.remove(0);
        let (first_attempt, first) = tokio::join!(
            tokio::time::timeout(Duration::from_secs(30), run(input, receiver.clone(),
                repository.clone(), external.clone(), until)),
            async {
                let result = async {
                    let first = read_raw().await?;
                    let oversized = "x".repeat(cap.get() + 1);
                    producer.send(
                        FutureRecord::<str, str>::to(&inbound).partition(1).payload(&oversized),
                        Duration::from_secs(5),
                    ).await.map_err(|(error, _)| error)?;
                    tokio::time::timeout(Duration::from_secs(20), async {
                        loop {
                            if confirmed(1).await? == Some(1) {
                                return Ok::<_, Failure>(());
                            }
                            tokio::time::sleep(Duration::from_millis(25)).await;
                        }
                    }).await??;
                    if confirmed(0).await?.is_some() {
                        return Err("The unconfirmed partition advanced before its retry".into());
                    }
                    Ok::<_, Failure>(first)
                }.await;
                let _ = stop.send(true);
                result
            }
        );
        first_attempt??;
        let first = first?;

        let current = repository.get_rule(rule).await?.ok_or("Missing test rule")?;
        repository.update_rule(rule, current.version, &crate::repository::NewRule {
            name: "Kafka rule after initial delivery".into(),
            vendor_name: current.vendor_name,
            product_name: current.product_name,
            description: current.description,
            definition: current.definition.0,
            samples: current.samples,
        }, &json!({"action":"ingest.parsing_rule.write","request_id":Uuid::new_v4()})).await?;
        for status in admin.create_topics([&NewTopic::new(&events, 1, TopicReplication::Fixed(1))], &options).await? {
            status.map_err(|(_, code)| code)?;
        }
        let input = repository.active_socket_inputs().await?.remove(0);
        let failures: StreamConsumer = kafka.clone().set("group.id", &failure_group)
            .set("auto.offset.reset", "earliest").create()?;
        failures.subscribe(&[&diagnostics])?;
        let replayed_events: StreamConsumer = kafka.clone().set("group.id", &event_group)
            .set("auto.offset.reset", "earliest").create()?;
        replayed_events.subscribe(&[&events])?;
        let (stop, until) = watch::channel(false);
        let (delivery, retry) = tokio::join!(
            tokio::time::timeout(Duration::from_secs(30), run(input, receiver, repository, external, until)),
            async {
                let result = async {
                    let raw = read_raw().await?;
                    let oversized = "x".repeat(cap.get() + 1);
                    producer.send(
                        FutureRecord::<str, str>::to(&inbound).partition(0).payload(&oversized),
                        Duration::from_secs(5),
                    ).await.map_err(|(error, _)| error)?;
                    let diagnostic = tokio::time::timeout(Duration::from_secs(15), async {
                        loop {
                            let message = failures.recv().await?;
                            let diagnostic: Value = serde_json::from_slice(message.payload().ok_or("Missing diagnostic")?)?;
                            if diagnostic["partition"] == 0 {
                                return Ok::<_, Failure>(diagnostic);
                            }
                        }
                    }).await??;
                    if diagnostic["code"] != "message_too_large" || diagnostic["offset"] != 1
                        || diagnostic.get("raw_data").is_some()
                    {
                        return Err("The receive diagnostic did not identify the oversized Kafka offset".into());
                    }
                    Ok::<_, Failure>(raw)
                }.await;
                let _ = stop.send(true);
                result
            },
        );
        let second = retry?;
        delivery??;
        if confirmed(0).await? != Some(2) {
            return Err("The confirmed Kafka messages did not advance the external offset".into());
        }
        let replayed = tokio::time::timeout(Duration::from_secs(15), replayed_events.recv()).await??;
        let replayed: Value = serde_json::from_slice(replayed.payload().ok_or("Missing replayed event")?)?;
        if replayed["metadata"]["transformation_info_list"][0]["name"] != "Kafka receive integration"
            || replayed["metadata"]["spx"]["parsing_rule_version"] != 1
        {
            return Err("Retry used the current rule instead of the prepared version".into());
        }
        let actual = first["received_at"].as_i64().ok_or("Missing first receive time")?;
        if actual < first_arrival {
            return Err(format!("Expected the Ingest arrival time, got {actual}").into());
        }
        if first["expires_at"] != actual + day || first != second {
            return Err("An unconfirmed retry changed the source record or expiration".into());
        }
        pool.close().await;
        Ok::<_, Failure>(())
    }.await;

    let _ = admin
        .delete_topics(&[&inbound, &events, &sources, &diagnostics], &options)
        .await;
    let _ = admin
        .delete_groups(
            &[&group, &inspect_group, &failure_group, &event_group],
            &options,
        )
        .await;
    sqlx::query(sqlx::AssertSqlSafe(format!(
        "DROP DATABASE {database} WITH (FORCE)"
    )))
    .execute(&mut pg_admin)
    .await
    .unwrap();
    result.unwrap();
}
