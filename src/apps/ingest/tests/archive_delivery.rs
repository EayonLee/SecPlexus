use std::time::Duration;

use base64::{Engine, engine::general_purpose::STANDARD};
use rdkafka::{
    ClientConfig,
    admin::{AdminClient, AdminOptions, NewTopic, TopicReplication},
    consumer::{Consumer, StreamConsumer},
    producer::{FutureProducer, FutureRecord},
    util::Timeout,
};
use serde_json::json;
use spx_ingest::{
    archive::{Archive, ArchiveLimits},
    events::Catalog,
    repository::event_store::EventStore,
};
use uuid::Uuid;

#[tokio::test]
#[ignore = "requires isolated Kafka and ClickHouse endpoints"]
async fn advances_kafka_after_archive_and_permanent_diagnostics_are_confirmed() {
    let brokers = std::env::var("SPX_TEST_KAFKA_BROKERS").expect("isolated Kafka endpoint");
    let suffix = Uuid::new_v4().simple().to_string();
    let events = format!("spx-test-archive-{suffix}");
    let failures = format!("spx-test-archive-failure-{suffix}");
    let group = format!("spx-test-archive-group-{suffix}");
    let raw_group = format!("spx-test-raw-group-{suffix}");
    let sources = format!("spx-test-source-records-{suffix}");
    let mut kafka = ClientConfig::new();
    kafka.set("bootstrap.servers", brokers);
    let admin: AdminClient<_> = kafka.create().unwrap();
    let admin_opts = AdminOptions::new().request_timeout(Some(Duration::from_secs(10)));
    for result in admin
        .create_topics(
            [
                &NewTopic::new(&events, 1, TopicReplication::Fixed(1)),
                &NewTopic::new(&failures, 1, TopicReplication::Fixed(1)),
                &NewTopic::new(&sources, 1, TopicReplication::Fixed(1)),
            ],
            &admin_opts,
        )
        .await
        .unwrap()
    {
        result.unwrap();
    }

    let mut url = url::Url::parse(&std::env::var("SPX_TEST_CLICKHOUSE_URL").unwrap()).unwrap();
    let user = url.username().to_owned();
    let password = url.password().unwrap_or_default().to_owned();
    url.set_username("").unwrap();
    url.set_password(None).unwrap();
    let client = clickhouse::Client::default()
        .with_url(url.to_string())
        .with_user(user)
        .with_password(password);
    let database = format!("spx_it_{suffix}");
    let store = EventStore::new(client.clone(), &database, Duration::from_secs(8)).unwrap();
    let id = Uuid::new_v4();
    let time = 1_787_000_000_123_i64;
    let sample = json!({
        "class_uid":4001,"category_uid":4,"activity_id":6,"type_uid":400106,"severity_id":0,"time":time,
        "src_endpoint":{"ip":"192.0.2.1"},
        "metadata":{"uid":id.to_string(),"version":"1.10.0","product":{"name":"Fixture","vendor_name":"Fixture"},"spx":{
            "input_id":Uuid::new_v4().to_string(),"contract_version":"v1","received_at":time,"parse.outcome":"ok"
        }}
    });
    let result = async {
        store.migrate().await?;
        let producer: FutureProducer = kafka.create()?;
        for payload in [sample.to_string(), "{}".into()] {
            producer
                .send(
                    FutureRecord::<str, str>::to(&events)
                        .partition(0)
                        .payload(&payload),
                    Timeout::After(Duration::from_secs(5)),
                )
                .await
                .map_err(|(error, _)| error)?;
        }
        let mut archive = Archive::connect(
            &kafka,
            &events,
            &failures,
            &group,
            store.clone(),
            Catalog::embedded()?,
            ArchiveLimits {
                batch_bytes: 128,
                ..ArchiveLimits::default()
            },
        )?;
        tokio::time::timeout(Duration::from_secs(20), async {
            let mut consumed = 0;
            while consumed < 2 {
                consumed += archive.run_batch().await?;
            }
            Ok::<_, Box<dyn std::error::Error>>(())
        })
        .await??;
        if store.read(id, time, time + 1).await? != Some(sample) {
            return Err("A valid event larger than the batch target was not archived".into());
        }
        let offsets = archive.committed_offsets().await?;
        assert_eq!(
            offsets
                .find_partition(&events, 0)
                .unwrap()
                .offset()
                .to_raw(),
            Some(2)
        );
        let input_id = Uuid::new_v4();
        let source_id = Uuid::new_v4();
        let expired_id = Uuid::new_v4();
        let received = chrono::Utc::now().timestamp_millis();
        let raw = b"  \x00\xfflog\r\n";
        let day = 86_400_000;
        for (record_id, received_at, expires_at, raw_data) in [
            (source_id, received, received + day, STANDARD.encode(raw)),
            (
                Uuid::new_v4(),
                received,
                received + day,
                "Invalid base64".into(),
            ),
            (source_id, received, received + day, STANDARD.encode(raw)),
            (
                expired_id,
                received - 2 * day,
                received - day,
                STANDARD.encode(raw),
            ),
        ] {
            let payload = json!({
                "input_id":input_id,"source_record_id":record_id,
                "received_at":received_at,"expires_at":expires_at,
                "raw_data":raw_data,
            })
            .to_string();
            producer
                .send(
                    FutureRecord::<str, str>::to(&sources)
                        .partition(0)
                        .payload(&payload),
                    Timeout::After(Duration::from_secs(5)),
                )
                .await
                .map_err(|(error, _)| error)?;
        }
        let mut source_archive = Archive::connect(
            &kafka,
            &sources,
            &failures,
            &raw_group,
            store.clone(),
            Catalog::embedded()?,
            ArchiveLimits::default(),
        )?;
        tokio::time::timeout(Duration::from_secs(20), async {
            let mut consumed = 0;
            while consumed < 4 {
                consumed += source_archive.run_source_batch().await?;
            }
            Ok::<_, Box<dyn std::error::Error>>(())
        })
        .await??;
        assert_eq!(
            store
                .read_source(input_id, received, source_id)
                .await?
                .map(|source| source.bytes),
            Some(raw.to_vec())
        );
        assert!(
            store
                .read_source(input_id, received - 2 * day, expired_id)
                .await?
                .is_none()
        );
        assert!(
            store
                .read_source(Uuid::new_v4(), received, source_id)
                .await?
                .is_none()
        );
        assert_eq!(
            source_archive
                .committed_offsets()
                .await?
                .find_partition(&sources, 0)
                .unwrap()
                .offset()
                .to_raw(),
            Some(4)
        );
        let failure_reader: StreamConsumer = kafka
            .clone()
            .set("group.id", format!("spx-test-failure-check-{suffix}"))
            .set("auto.offset.reset", "earliest")
            .create()?;
        failure_reader.subscribe(&[&failures])?;
        let msg = tokio::time::timeout(Duration::from_secs(15), failure_reader.recv()).await??;
        let diagnostic: serde_json::Value =
            serde_json::from_slice(rdkafka::Message::payload(&msg).unwrap())?;
        assert_eq!(diagnostic["offset"], 1);
        assert_eq!(diagnostic["code"], "invalid_event");
        let msg = tokio::time::timeout(Duration::from_secs(15), failure_reader.recv()).await??;
        let diagnostic: serde_json::Value =
            serde_json::from_slice(rdkafka::Message::payload(&msg).unwrap())?;
        assert_eq!(diagnostic["topic"], sources);
        assert_eq!(diagnostic["partition"], 0);
        assert_eq!(diagnostic["offset"], 1);
        assert_eq!(diagnostic["code"], "invalid_source_record");
        assert_eq!(diagnostic["stage"], "archive");
        assert!(diagnostic.get("raw_data").is_none());
        Ok::<_, Box<dyn std::error::Error>>(())
    }
    .await;

    client
        .query("DROP DATABASE IF EXISTS ? SYNC")
        .bind(clickhouse::sql::Identifier(&database))
        .execute()
        .await
        .unwrap();
    for response in admin
        .delete_topics(&[&events, &failures, &sources], &admin_opts)
        .await
        .unwrap()
    {
        response.unwrap();
    }
    result.unwrap();
}
