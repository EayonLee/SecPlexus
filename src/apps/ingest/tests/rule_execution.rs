use std::num::NonZeroUsize;

use serde_json::{Value, json};
use spx_ingest::{
    ParseLimits,
    events::{Catalog, EventContext, EventError},
    parsing_rules::{CompiledRule, Evaluation, RuleDefinition},
};

fn compile(definition: Value) -> CompiledRule {
    let catalog = Catalog::embedded().unwrap();
    let definition = serde_json::from_value::<RuleDefinition>(definition).unwrap();
    let limits = ParseLimits::for_message_limit(NonZeroUsize::new(65_536).unwrap());
    CompiledRule::compile(&definition, &catalog, limits).unwrap()
}

fn rule() -> CompiledRule {
    compile(json!({
        "parser": {"type": "vrl", "source": ". = {\"fields\": parse_json!(.message)}"},
        "event_contract_version": "v1",
        "match_conditions": {"mode": "all", "conditions": [
            {"operator": "contains", "values": ["request.path", "request/path"]},
            {"operator": "not_contains", "values": ["ignored"]}
        ]},
        "additional_fields": [{"name": "activity", "value": {"type": "integer", "value": "6"}}],
        "output_mappings": [{"class_uid": 4002, "fields": [
            {"target_path": "activity_id", "source_path": "/activity"},
            {"target_path": "severity_id", "source_path": "/severity", "default": {"type": "integer", "value": "0"}},
            {"target_path": "time", "default": {"type": "received_at"}},
            {"target_path": "http_request.url.path", "source_path": "/request.path"}
        ]}]
    }))
}

fn context() -> EventContext<'static> {
    EventContext {
        input_id: "48db5876-eb08-417e-bedd-566eea90af37",
        event_id: "0672da5a-3dd6-431a-be09-6e9b726b15b4",
        vendor: "Example",
        product: "Web Gateway",
        rule: None,
        received_at_ms: 1_787_000_000_000,
    }
}

#[test]
fn matching_runs_before_parsing_and_literals_feed_the_same_mapping() {
    let rule = rule();
    let catalog = Catalog::embedded().unwrap();
    let context = context();
    assert!(matches!(
        rule.evaluate("ignored request.path: not JSON", context.received_at_ms),
        Ok(Evaluation::Skipped)
    ));
    let Evaluation::Candidates(mut candidates) = rule
        .evaluate(
            r#"{"request.path":"/p%2Fq","trace":9007199254740993}"#,
            context.received_at_ms,
        )
        .unwrap()
    else {
        panic!("expected fields");
    };
    let fields = candidates.remove(0).unwrap();
    assert_eq!(fields.fields["activity"], 6);
    assert_eq!(fields.fields["trace"], 9007199254740993i64);
    let event = rule.normalize(fields, &catalog, context).unwrap();
    assert_eq!(event["class_uid"], 4002);
    assert_eq!(event["http_request"]["url"]["path"], "/p%2Fq");
    assert_eq!(event["severity_id"], 0);
    assert_eq!(event["time"], context.received_at_ms);
}

#[test]
fn configured_values_do_not_mask_null_or_override_script_fields() {
    let rule = rule();
    let context = context();
    let catalog = Catalog::embedded().unwrap();
    let Evaluation::Candidates(mut results) = rule
        .evaluate(
            r#"{"request.path":"/ok","severity":null}"#,
            context.received_at_ms,
        )
        .unwrap()
    else {
        panic!("expected fields");
    };
    assert_eq!(
        rule.normalize(results.remove(0).unwrap(), &catalog, context)
            .unwrap_err(),
        EventError::InvalidField("severity_id".into())
    );
    let Evaluation::Candidates(mut results) = rule
        .evaluate(
            r#"{"request.path":"/ok","activity":2}"#,
            context.received_at_ms,
        )
        .unwrap()
    else {
        panic!("expected fields");
    };
    assert!(
        matches!(results.remove(0), Err(EventError::FieldConflict(name)) if name == "activity")
    );
}
