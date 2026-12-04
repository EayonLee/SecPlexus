use std::num::NonZeroUsize;
use std::str::FromStr;
use std::time::Duration;

use base64::{Engine, engine::general_purpose::STANDARD};
use rdkafka::admin::{AdminClient, AdminOptions, NewTopic, TopicReplication};
use rdkafka::consumer::{Consumer, StreamConsumer};
use rdkafka::{ClientConfig, Message};
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use spx_iam_client::Iam;
use spx_ingest::ParseLimits;
use spx_ingest::api::{ApiLimits, StateData, router};
use spx_ingest::config::HttpLimits;
use spx_ingest::events::Catalog;
use spx_ingest::inputs::{ExecutionCapacity, Receiver};
use spx_ingest::observation::{Observation, keys};
use spx_ingest::repository::event_store::EventStore;
use spx_ingest::repository::{NewRule, Repository};
use sqlx::{Connection, PgConnection, PgPool, postgres::PgConnectOptions};
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::{TcpListener, TcpStream};
use uuid::Uuid;

#[tokio::test]
#[ignore = "requires isolated PostgreSQL, Redis and Kafka endpoints"]
async fn device_http_rejects_invalid_tokens_and_delivers_vrl_events() {
    let suffix = Uuid::new_v4().simple().to_string();
    let database = format!("spx_http_{suffix}");
    let events = format!("spx-test-http-{suffix}");
    let failures = format!("spx-test-http-failures-{suffix}");
    let group = format!("spx-test-http-{suffix}");
    let sources = format!("spx-test-http-sources-{suffix}");
    let original_group = format!("spx-test-http-originals-{suffix}");
    let input = Uuid::new_v4();
    let pg =
        PgConnectOptions::from_str(&std::env::var("SPX_TEST_POSTGRESQL_URL").unwrap()).unwrap();
    let redis = std::env::var("SPX_TEST_REDIS_URL").unwrap();
    let mut kafka = ClientConfig::new();
    kafka.set(
        "bootstrap.servers",
        std::env::var("SPX_TEST_KAFKA_BROKERS").unwrap(),
    );
    let admin: AdminClient<_> = kafka.create().unwrap();
    let options = AdminOptions::new().request_timeout(Some(Duration::from_secs(10)));
    let mut pg_admin = PgConnection::connect_with(&pg).await.unwrap();
    sqlx::query(sqlx::AssertSqlSafe(format!("CREATE DATABASE {database}")))
        .execute(&mut pg_admin)
        .await
        .unwrap();

    let result = async {
        for result in admin.create_topics(
            [
                &NewTopic::new(&events, 1, TopicReplication::Fixed(1)),
                &NewTopic::new(&failures, 1, TopicReplication::Fixed(1)),
                &NewTopic::new(&sources, 1, TopicReplication::Fixed(1)),
            ],
            &options,
        ).await? {
            result.map_err(|(_, code)| code)?;
        }
        let pool = PgPool::connect_with(pg.database(&database)).await?;
        let repository = Repository::new(pool.clone());
        repository.migrate().await?;
        let token = format!("spx_{suffix}");
        let record = " {\"ip\":\"192.0.2.50\"}\r\n";
        let rule = Uuid::new_v4();
        repository.create_rule(rule, &NewRule {
            name: "HTTP wire VRL integration test".into(),
            vendor_name: "Fixture".into(),
            product_name: "Source".into(),
            description: Some("Validate HTTP routing and publication".into()),
            definition: serde_json::from_value(json!({
                "parser":{"type":"vrl","source":"log = parse_json!(.message)\n. = {\"fields\":{\"ip\":log.ip}}"},
                "event_contract_version":"v1","output_mappings":[{"class_uid":4001,"fields":[
                    {"target_path":"time","default":{"type":"received_at"}},
                    {"target_path":"activity_id","default":{"type":"integer","value":"6"}},
                    {"target_path":"severity_id","default":{"type":"integer","value":"0"}},
                    {"target_path":"src_endpoint.ip","source_path":"/ip"}
                ]}]
            }))?,
            samples: vec![record.into()],
        }, &json!({"action":"ingest.parsing_rule.write","request_id":Uuid::new_v4()})).await?;
        sqlx::query("INSERT INTO ingest.inputs (id, name, protocol, parsing_rule_id, configuration, enabled)
            VALUES ($1, 'HTTP wire input', 'http', $2, $3, true)")
            .bind(input).bind(rule).bind(json!({
                "token_sha256": format!("{:x}",Sha256::digest(token.as_bytes())),
                "raw_retention":{"enabled":true,"days":1,"max_bytes":512}
            }))
            .execute(&pool).await?;

        let observation = Observation::connect(&redis).await?;
        let limits = ParseLimits {
            script_bytes: NonZeroUsize::new(65_536).unwrap(),
            message_bytes: NonZeroUsize::new(65_536).unwrap(),
            output_bytes: NonZeroUsize::new(256 * 1024).unwrap(),
            output_events: NonZeroUsize::new(50).unwrap(),
            execution_time: Duration::from_secs(1),
        };
        let receiver = Receiver::new(&kafka, &events, &failures, Catalog::embedded()?, limits, ExecutionCapacity { workers: 2, bytes: NonZeroUsize::new(1024 * 1024).unwrap() }, observation.clone())?.with_source_records(&sources);
        let store = EventStore::new(clickhouse::Client::default().with_url("http://127.0.0.1:1"), "unused", Duration::from_secs(1))?;
        let state = StateData::new(
            repository, store, Iam::new("http://127.0.0.1:1/".parse()?, suffix.clone())?,
            Catalog::embedded()?, receiver,
            ApiLimits { sample_bytes: limits.message_bytes, http: HttpLimits {
                body_bytes: 65_536, concurrency: NonZeroUsize::new(4).unwrap(), rate: 30.0, burst: 2,
            }}, observation.clone(),
        );
        let listener = TcpListener::bind("127.0.0.1:0").await?;
        let address = listener.local_addr()?;
        let server = tokio::spawn(async move { axum::serve(listener, router(state)).await });
        let requests = async {
            let denied = post(address, input, "invalid", record.as_bytes()).await?;
            let accepted = post(address, input, &token, record.as_bytes()).await?;
            for response in [&denied, &accepted] {
                if !response.lines().any(|line| line == "x-content-type-options: nosniff") {
                    return Err("Direct HTTP responses must prevent MIME sniffing".into());
                }
            }
            let bad = b"fixture \xff";
            let failed = post(address, input, &token, bad).await?;
            assert!(failed.starts_with("HTTP/1.1 202"), "{failed}");
            assert!(observation.flush().await);
            let mut redis_reader = redis::Client::open(redis.as_str())?.get_multiplexed_async_connection().await?;
            let cached: Vec<String> = redis::cmd("ZREVRANGE").arg(keys::recent_diagnostics(input)).arg(0).arg(0)
                .query_async(&mut redis_reader).await?;
            let diagnostic: Value = serde_json::from_str(cached.first().ok_or("expected a diagnostic index entry")?)?;
            assert_eq!(diagnostic["code"], "invalid_encoding");
            assert_eq!(diagnostic["raw_data_status"], "queued");
            assert!(diagnostic.get("raw_data").is_none());
            let reader: StreamConsumer = kafka.clone().set("group.id", &group)
                .set("auto.offset.reset", "earliest").create()?;
            reader.subscribe(&[&events])?;
            let published = tokio::time::timeout(Duration::from_secs(15), reader.recv()).await??;
            let event: Value = serde_json::from_slice(published.payload().ok_or("missing payload")?)?;
            let raw_reader: StreamConsumer = kafka.clone().set("group.id", &original_group)
                .set("auto.offset.reset", "earliest").create()?;
            raw_reader.subscribe(&[&sources])?;
            let original = tokio::time::timeout(Duration::from_secs(15), raw_reader.recv()).await??;
            let original: Value = serde_json::from_slice(original.payload().ok_or("missing raw payload")?)?;
            let decoded = STANDARD.decode(original["raw_data"].as_str().ok_or("missing raw_data")?)?;
            assert_eq!(decoded, record.as_bytes());
            assert_eq!(original["source_record_id"], event["metadata"]["spx"]["source_record_id"]);
            assert_eq!(event["metadata"]["spx"]["raw_data_status"], "queued");
            assert!(event.get("raw_data").is_none());
            let second = tokio::time::timeout(Duration::from_secs(15), raw_reader.recv()).await??;
            let second: Value = serde_json::from_slice(second.payload().ok_or("missing raw payload")?)?;
            assert_eq!(STANDARD.decode(second["raw_data"].as_str().ok_or("missing raw data")?)?, bad);
            assert_eq!(second["source_record_id"], diagnostic["source_record_id"]);
            Ok::<_, Box<dyn std::error::Error>>((denied, accepted, event))
        }.await;
        server.abort();
        let _ = server.await;
        pool.close().await;
        requests
    }.await;

    let mut redis = redis::Client::open(redis)
        .unwrap()
        .get_multiplexed_async_connection()
        .await
        .unwrap();
    redis::cmd("DEL")
        .arg(keys::rate_limit(input))
        .arg(keys::recent_diagnostics(input))
        .query_async::<()>(&mut redis)
        .await
        .unwrap();
    let _ = admin
        .delete_topics(&[&events, &failures, &sources], &options)
        .await;
    let _ = admin
        .delete_groups(&[&group, &original_group], &options)
        .await;
    sqlx::query(sqlx::AssertSqlSafe(format!(
        "DROP DATABASE {database} WITH (FORCE)"
    )))
    .execute(&mut pg_admin)
    .await
    .unwrap();
    let (denied, accepted, event) = result.unwrap();
    assert!(denied.starts_with("HTTP/1.1 401"));
    assert!(accepted.starts_with("HTTP/1.1 202"), "{accepted}");
    let (headers, body) = denied.split_once("\r\n\r\n").unwrap();
    let header = headers
        .lines()
        .find_map(|line| line.strip_prefix("x-request-id: "))
        .unwrap();
    let payload: spx_http::Envelope<Option<Value>> = serde_json::from_str(body).unwrap();
    assert_eq!(payload.code, spx_http::Code::Unauthenticated);
    assert_eq!(
        payload.message,
        spx_http::Code::Unauthenticated.definition().message
    );
    assert_eq!(payload.request_id, Uuid::parse_str(header).unwrap());
    assert!(payload.data.is_none());
    let (_, body) = accepted.split_once("\r\n\r\n").unwrap();
    let payload: Value = serde_json::from_str(body).unwrap();
    assert_eq!(payload, json!({"accepted": 1, "skipped": 0, "rejected": 0}));
    assert_eq!(event["src_endpoint"]["ip"], "192.0.2.50");
    assert_eq!(event["metadata"]["spx"]["input_id"], input.to_string());
}

async fn post(
    address: std::net::SocketAddr,
    input: Uuid,
    token: &str,
    record: &[u8],
) -> std::io::Result<String> {
    let mut stream = TcpStream::connect(address).await?;
    let request = format!(
        "POST /api/v1/ingest/events/{input} HTTP/1.1\r\nHost: {address}\r\nAuthorization: Bearer {token}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
        record.len(),
    );
    stream.write_all(request.as_bytes()).await?;
    stream.write_all(record).await?;
    let mut response = String::new();
    tokio::time::timeout(
        Duration::from_secs(15),
        stream.read_to_string(&mut response),
    )
    .await??;
    Ok(response)
}
