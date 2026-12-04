use std::num::NonZeroUsize;
use std::time::Duration;

use spx_ingest::events::{Catalog, EventError};
use spx_ingest::inputs::kafka_record::{KafkaRecord, Outcome, ParsingContext};
use spx_ingest::{ParseError, ParseLimits, parsing_rules::CompiledRule};
use uuid::uuid;

#[test]
fn keeps_candidate_positions_and_ids_on_replay() {
    let catalog = Catalog::embedded().unwrap();
    let rule = rule();
    let message = r#"[
      {"class_uid":0,"fields":{"activity_id":0,"time":1,"severity_id":0}},
      3,
      {"class_uid":0,"fields":{"activity_id":0,"time":1,"severity_id":"unknown"}},
      {"class_uid":0,"fields":{"activity_id":0,"time":2,"severity_id":0}}
    ]"#;
    let record = KafkaRecord {
        topic_id: uuid!("f7e19f67-06c1-4751-9af1-1ef2b44c34a8"),
        partition: 2,
        offset: 17,
        received_at_ms: 3,
        message: message.as_bytes(),
    };
    let context = ParsingContext {
        input_id: uuid!("7e5ecb5e-182e-47b9-bdf4-34dbaedb17a2"),
        input_revision: 4,
        input_name: "Fixture input",
        vendor: "Test Vendor",
        product: "Test Product",
        rule_id: uuid!("1f1f6866-976a-4ad0-aed7-63ce487a8280"),
        rule_version: 11,
        rule_name: "Fixture rule",
    };
    let first = record.normalize(context, &rule, &catalog);
    let replay = record.normalize(context, &rule, &catalog);

    assert_eq!(first, replay);
    assert_eq!(first.outputs.len(), 4);
    assert_ne!(first.outputs[0].id, first.outputs[3].id);
    assert_eq!(
        first.outputs[1].outcome,
        Outcome::InvalidCandidate(EventError::InvalidCandidate)
    );
    assert_eq!(
        first.outputs[2].outcome,
        Outcome::InvalidCandidate(EventError::InvalidField("severity_id".into()))
    );
    let contract: serde_json::Value =
        serde_json::from_str(include_str!("../schema/events/event-contract.json")).unwrap();
    for index in [0, 3] {
        let output = &first.outputs[index];
        assert_eq!(output.index, Some(index));
        let Outcome::Event(event) = &output.outcome else {
            panic!("{output:?}");
        };
        assert_eq!(event["metadata"]["uid"], output.id.to_string());
        assert_eq!(
            event["metadata"]["spx"]["source_record_id"],
            first.source_record_id.to_string()
        );
        assert_eq!(event["metadata"]["spx"]["parsing_rule_version"], 11);
        for field in event["metadata"]["spx"].as_object().unwrap().keys() {
            let path = format!("metadata.spx.{field}");
            assert!(
                contract["extensions"].get(&path).is_some(),
                "Published event field has no contract: {path}",
            );
        }
    }
    let oversized = KafkaRecord {
        message: b"bad JSON",
        ..record
    }
    .normalize(context, &rule, &catalog);
    assert_eq!(oversized.outputs.len(), 1);
    assert_eq!(oversized.outputs[0].index, None);
    assert_eq!(
        oversized.outputs[0].outcome,
        Outcome::InvalidRecord(ParseError::ExecutionFailed)
    );
    assert_ne!(oversized.outputs[0].id, first.outputs[0].id);
    let new_topic = KafkaRecord {
        topic_id: uuid!("d835c61c-0ed1-41a7-b699-73507ae68ddb"),
        ..record
    };
    assert_ne!(
        new_topic
            .normalize(context, &rule, &catalog)
            .source_record_id,
        first.source_record_id
    );
}

fn rule() -> CompiledRule {
    CompiledRule::compile(
        &serde_json::from_value(serde_json::json!({
            "parser": {"type": "vrl", "source": ". = parse_json!(.message)"},
            "event_contract_version": "v1",
            "output_mappings": [{"class_uid":0,"fields":[
                {"target_path":"time","source_path":"/time"},
                {"target_path":"activity_id","source_path":"/activity_id"},
                {"target_path":"severity_id","source_path":"/severity_id"}
            ]}]
        }))
        .unwrap(),
        &Catalog::embedded().unwrap(),
        ParseLimits {
            script_bytes: NonZeroUsize::new(1024).unwrap(),
            message_bytes: NonZeroUsize::new(1024).unwrap(),
            output_bytes: NonZeroUsize::new(1024).unwrap(),
            output_events: NonZeroUsize::new(5).unwrap(),
            execution_time: Duration::from_secs(1),
        },
    )
    .unwrap()
}

#[test]
fn an_interrupted_evaluation_produces_a_record_diagnostic() {
    let catalog = Catalog::embedded().unwrap();
    let rule = CompiledRule::compile(
        &serde_json::from_value(serde_json::json!({
            "parser":{"type":"vrl","source":". = {}"},
            "event_contract_version":"v1","output_mappings":[]
        }))
        .unwrap(),
        &catalog,
        ParseLimits {
            script_bytes: NonZeroUsize::new(32).unwrap(),
            message_bytes: NonZeroUsize::new(32).unwrap(),
            output_bytes: NonZeroUsize::new(32).unwrap(),
            output_events: NonZeroUsize::new(1).unwrap(),
            execution_time: Duration::ZERO,
        },
    )
    .unwrap();
    let record = KafkaRecord {
        topic_id: uuid!("f7e19f67-06c1-4751-9af1-1ef2b44c34a8"),
        partition: 0,
        offset: 2,
        received_at_ms: 3,
        message: b"{}",
    };
    let context = ParsingContext {
        input_id: uuid!("7e5ecb5e-182e-47b9-bdf4-34dbaedb17a2"),
        input_revision: 4,
        input_name: "Fixture input",
        vendor: "Test Vendor",
        product: "Test Product",
        rule_id: uuid!("1f1f6866-976a-4ad0-aed7-63ce487a8280"),
        rule_version: 11,
        rule_name: "Fixture rule",
    };

    assert_eq!(
        record.normalize(context, &rule, &catalog).outputs[0].outcome,
        Outcome::InvalidRecord(ParseError::ExecutionInterrupted)
    );
}
