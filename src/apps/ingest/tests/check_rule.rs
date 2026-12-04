use std::process::Command;

use serde_json::Value;

#[test]
fn check_rule_normalizes_full_sample_and_rejects_it_whole_at_lower_limit() {
    let paths = [
        "--builtin",
        "fd834b21-9f44-48c3-83cf-ddcaaa49dec3",
        "schema/parsing_rules/testdata/skyeye/kafka-json/http-post-ipv6.input.log",
    ];
    let result = Command::new(env!("CARGO_BIN_EXE_ingest"))
        .args(["check-rule", "--received-at-ms", "1787000000000"])
        .args(paths)
        .output()
        .unwrap();
    assert!(
        result.status.success(),
        "{}",
        String::from_utf8_lossy(&result.stderr)
    );
    let samples: Value = serde_json::from_slice(&result.stdout).unwrap();
    let event = &samples[0]["events"][0];
    assert_eq!(event["class_uid"], 4002);
    assert_eq!(event["connection_info"]["uid"], "9007199254740993");
    assert_eq!(event["time"], 1_787_000_000_000_i64);

    let result = Command::new(env!("CARGO_BIN_EXE_ingest"))
        .args([
            "check-rule",
            "--sample-bytes",
            "32",
            "--received-at-ms",
            "1787000000000",
        ])
        .args(paths)
        .output()
        .unwrap();
    assert!(!result.status.success());
    let samples: Value = serde_json::from_slice(&result.stdout).unwrap();
    assert_eq!(samples[0]["events"].as_array().unwrap().len(), 0);
    assert_eq!(samples[0]["diagnostics"][0]["code"], "message_too_large");
}
