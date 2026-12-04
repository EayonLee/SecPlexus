use std::time::Duration;

use serde_json::json;
use spx_ingest::events::Catalog;
use spx_ingest::repository::event_store::{EventStore, StoreError};
use uuid::Uuid;

// Run explicitly with the team's isolated ClickHouse endpoint.
#[tokio::test]
#[ignore = "requires SPX_TEST_CLICKHOUSE_URL"]
async fn initializes_archive_and_reads_back_a_retried_event() {
    let endpoint = std::env::var("SPX_TEST_CLICKHOUSE_URL").expect("test ClickHouse URL");
    let mut url = url::Url::parse(&endpoint).unwrap();
    let user = url.username().to_owned();
    let password = url.password().unwrap_or_default().to_owned();
    url.set_username("").unwrap();
    url.set_password(None).unwrap();
    let client = clickhouse::Client::default()
        .with_url(url.to_string())
        .with_user(user)
        .with_password(password);
    let database = format!("spx_it_{}", Uuid::new_v4().simple());
    let store = EventStore::new(client.clone(), &database, Duration::from_secs(10)).unwrap();
    let catalog = Catalog::embedded().unwrap();
    let id = Uuid::new_v4();
    let time = 1_787_000_000_123;
    let document = json!({
        "class_uid":4001, "category_uid":4, "activity_id":6, "type_uid":400106,
        "time":time, "severity_id":0, "src_endpoint":{"ip":"192.0.2.10","port":443},
        "metadata":{
            "uid":id.to_string(), "version":"1.10.0",
            "product":{"vendor_name":"Example vendor","name":"Example"},
            "spx":{"input_id":Uuid::new_v4().to_string(), "received_at": time + 5,
                "contract_version":"v1", "parse.outcome":"ok"}
        }
    });
    let result = async {
        store.migrate().await?;
        store.migrate().await?;
        store.check_schema().await?;
        store.check_permissions().await?;
        store.check_read_permissions().await?;
        let schema = client.clone().with_database(&database);
        schema
            .query("ALTER TABLE source_records MODIFY TTL toDateTime(expires_at) + INTERVAL 1 DAY")
            .execute()
            .await?;
        if !matches!(store.check_schema().await, Err(StoreError::Schema(_))) {
            return Err(StoreError::Schema(
                "A later physical deletion deadline was accepted",
            ));
        }
        schema
            .query("ALTER TABLE source_records MODIFY TTL toDateTime(expires_at) DELETE")
            .execute()
            .await?;
        store.check_schema().await?;
        let raw = document.to_string();
        let event = store.project(&catalog, &raw)?;
        store.insert(std::slice::from_ref(&event)).await?;
        store.insert(&[event]).await?;
        assert!(store.read(id, time - 1, time).await?.is_none());
        assert_eq!(
            store.read(id, time, time + 1).await?,
            Some(document.clone())
        );

        let mut with_raw_data = document.clone();
        with_raw_data["raw_data"] = json!("source fixture kept outside ordinary event storage");
        assert!(matches!(
            store.project(&catalog, &with_raw_data.to_string()),
            Err(StoreError::InvalidEvent("raw_data"))
        ));

        let invalid = json!({"class_uid":4001});
        assert!(matches!(
            store.project(&catalog, &invalid.to_string()),
            Err(StoreError::InvalidEvent(_))
        ));
        Ok::<_, StoreError>(())
    }
    .await;
    client
        .query("DROP DATABASE IF EXISTS ?")
        .bind(clickhouse::sql::Identifier(&database))
        .execute()
        .await
        .unwrap();
    result.unwrap();
}

#[test]
fn archive_validates_nested_event_contract_fields() {
    let store = EventStore::new(
        clickhouse::Client::default(),
        "spx_test_projection",
        Duration::from_secs(1),
    )
    .unwrap();
    let catalog = Catalog::embedded().unwrap();
    let time = 1_787_000_000_123_i64;
    let mut event = json!({
        "class_uid": 4002, "category_uid": 4, "activity_id": 0, "type_uid": 400200,
        "severity_id": 0, "time": time, "http_request": {"url": {"path": "/fixture"}},
        "metadata": {
            "uid": Uuid::new_v4(),
            "version": "1.10.0",
            "product": {"name":"Fixture","vendor_name":"Fixture"},
            "spx": {
                "input_id": Uuid::new_v4(), "received_at": time,
                "contract_version": "v1", "parse.outcome": "ok"
            }
        }
    });
    assert!(store.project(&catalog, &event.to_string()).is_ok());
    event["http_request"]["url"]["path"] = json!(42);
    assert!(matches!(
        store.project(&catalog, &event.to_string()),
        Err(StoreError::InvalidEvent(_))
    ));
}
