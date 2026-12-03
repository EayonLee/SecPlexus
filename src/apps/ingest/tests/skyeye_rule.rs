use std::fs;
use std::num::NonZeroUsize;
use std::path::Path;
use std::time::Duration;

use serde_json::Value;
use spx_ingest::events::{Catalog, EventContext};
use spx_ingest::{
    ParseLimits, PreviewPhase,
    parsing_rules::{CompiledRule, builtin_definition},
    render_sample,
};

#[test]
fn single_skyeye_kafka_rule_matches_reference_outputs() {
    check_fixtures("fd834b21-9f44-48c3-83cf-ddcaaa49dec3", "kafka-json", 13);
}

#[test]
fn nds_syslog_rule_matches_reference_outputs() {
    check_fixtures("d441554c-7730-45c5-b9e7-90d917723df3", "syslog-kv", 15);
}

fn check_fixtures(id: &str, protocol: &str, expected_count: usize) {
    let directory = Path::new(env!("CARGO_MANIFEST_DIR")).join("schema/parsing_rules");
    let catalog = Catalog::embedded().unwrap();
    let rule = CompiledRule::compile(
        &builtin_definition(id.parse().unwrap()).unwrap(),
        &catalog,
        ParseLimits {
            script_bytes: NonZeroUsize::new(64 * 1024).unwrap(),
            message_bytes: NonZeroUsize::new(64 * 1024).unwrap(),
            output_bytes: NonZeroUsize::new(256 * 1024).unwrap(),
            output_events: NonZeroUsize::new(50).unwrap(),
            execution_time: Duration::from_secs(1),
        },
    )
    .unwrap();
    let fixtures = directory.join("testdata/skyeye").join(protocol);
    let mut checked = 0;
    for entry in fs::read_dir(fixtures).unwrap() {
        let path = entry.unwrap().path();
        let Some(prefix) = path
            .file_name()
            .and_then(|name| name.to_str())
            .and_then(|name| name.strip_suffix(".input.log"))
        else {
            continue;
        };
        let expected: Value = serde_json::from_slice(
            &fs::read(path.with_file_name(format!("{prefix}.expected.json"))).unwrap(),
        )
        .unwrap();
        let sample = fs::read_to_string(&path).unwrap();
        let result = render_sample(
            &catalog,
            &rule,
            &sample,
            EventContext {
                input_id: "f4cfe036-5200-4d01-9927-16cb43cc9446",
                event_id: "",
                vendor: "奇安信",
                product: "天眼流量传感器",
                received_at_ms: 1_787_000_000_000,
                rule: None,
            },
            checked,
            PreviewPhase::Events,
        );
        assert!(
            result.diagnostics.is_empty(),
            "{prefix}: {:?}",
            result.diagnostics
        );
        let [event] = result.events.as_slice() else {
            panic!("{prefix}: expected one event");
        };
        let at = |key: &str| {
            key.split('.')
                .try_fold(event, |value, part| value.get(part))
        };
        for (key, value) in expected["fields"].as_object().unwrap() {
            assert_eq!(at(key), Some(value), "{prefix}: {key}");
        }
        for key in expected["absent"].as_array().unwrap() {
            assert!(at(key.as_str().unwrap()).is_none(), "{prefix}: {key}");
        }
        assert_eq!(event["time"], 1_787_000_000_000_i64);
        checked += 1;
    }
    assert!(checked >= expected_count);
}
