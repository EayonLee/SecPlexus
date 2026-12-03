use serde_json::json;
use spx_ingest::events::{Catalog, EventContext, EventError, RuleProvenance};

fn context() -> EventContext<'static> {
    EventContext {
        input_id: "f4cfe036-5200-4d01-9927-16cb43cc9446",
        event_id: "7232a33c-248f-4c07-8e1b-b5353a275254",
        vendor: "奇安信",
        product: "天眼流量传感器",
        rule: None,
        received_at_ms: 1_787_000_000_100,
    }
}

#[test]
fn derives_classification_and_stamps_platform_metadata() {
    let catalog = Catalog::embedded().unwrap();
    let mut candidate = json!({
        "class_uid": 4002,
        "activity_id": 6,
        "severity_id": 0,
        "time": 1_787_000_000_000_i64,
        "http_request": {"http_method": "POST", "url": {"path": "/p%2Fq"}},
        "src_endpoint": {"ip": "2001:db8::10", "port": 50000},
        "connection_info": {"uid": "9007199254740993", "direction_id": 0}
    });
    let event = catalog.normalize(candidate.clone(), context()).unwrap();
    assert_eq!(event["category_uid"], 4);
    assert_eq!(event["type_uid"], 400206);
    assert_eq!(event["metadata"]["uid"], context().event_id);
    assert_eq!(event["metadata"]["version"], "1.10.0");
    assert_eq!(event["metadata"]["spx"]["input_id"], context().input_id);
    assert_eq!(event["connection_info"]["uid"], "9007199254740993");
    assert_eq!(event["connection_info"]["direction_id"], 0);

    candidate["connection_info"]
        .as_object_mut()
        .unwrap()
        .remove("direction_id");
    assert_eq!(
        catalog.normalize(candidate, context()).unwrap_err(),
        EventError::MissingField("connection_info.direction_id".into())
    );
}

#[test]
fn distinguishes_unknown_classes_reserved_fields_and_invalid_values() {
    let catalog = Catalog::embedded().unwrap();
    let cases = [
        (json!({"class_uid":123456}), EventError::UnknownClass),
        (
            json!({"class_uid":0,"metadata":{"uid":"forged"}}),
            EventError::ReservedField("metadata.uid".into()),
        ),
        (
            json!({"class_uid":0,"activity_id":0,"severity_id":"0","time":1}),
            EventError::InvalidField("severity_id".into()),
        ),
        (
            json!({"class_uid":0,"activity_id":0,"severity_id":99,"time":1}),
            EventError::MissingField("severity".into()),
        ),
        (
            json!({"class_uid":4003,"activity_id":1,"severity_id":0,"time":1,"src_endpoint":{"ip":"not-an-ip"}}),
            EventError::InvalidField("src_endpoint.ip".into()),
        ),
        (
            json!({"class_uid":4003,"activity_id":1,"severity_id":0,"time":1,"src_endpoint":{"port":53}}),
            EventError::MissingField("src_endpoint.ip".into()),
        ),
    ];

    for (candidate, expected) in cases {
        assert_eq!(
            catalog.normalize(candidate, context()).unwrap_err(),
            expected
        );
    }
}

#[test]
fn email_activity_enforces_address_scope_and_preserves_official_provenance() {
    let catalog = Catalog::embedded().unwrap();
    let id = uuid::Uuid::new_v4();
    let context = EventContext {
        rule: Some(RuleProvenance {
            id: Some(id),
            version: Some(2),
            name: "Mail gateway",
        }),
        ..context()
    };
    let mut candidate = json!({
        "class_uid":4009,"activity_id":2,"direction_id":1,"severity_id":1,"time":1_787_000_000_000_i64,
        "email":{"from":"source@example.com","to":["recipient@example.net"],"subject":"Fixture subject",
            "message_uid":"<fixture@example.com>","urls":[{"url_string":"https://example.net/mail"}],
            "files":[{"name":"fixture.txt","size":8,"type_id":1}]},
        "from":"bounce@example.com","to":["relay@example.net"]
    });
    let event = catalog.normalize(candidate.clone(), context).unwrap();
    assert_eq!(event["class_uid"], 4009);
    assert_eq!(event["email"]["from"], "source@example.com");
    assert_eq!(event["email"]["to"][0], "recipient@example.net");
    assert_eq!(event["metadata"]["product"]["vendor_name"], context.vendor);
    assert_eq!(event["metadata"]["product"]["name"], context.product);
    assert_eq!(
        event["metadata"]["transformation_info_list"][0]["name"],
        "Mail gateway"
    );
    assert_eq!(
        event["metadata"]["transformation_info_list"][0]["uid"],
        id.to_string()
    );
    assert_eq!(event["metadata"]["spx"]["parsing_rule_version"], 2);
    let email = candidate["email"].as_object_mut().unwrap();
    email.remove("from");
    email.remove("to");
    assert!(catalog.normalize(candidate, context).is_err());
}
