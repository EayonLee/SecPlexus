//! 在发布模式下量测脚本编译及单条样例的解析、OCSF 校验与序列化。

use std::{hint::black_box, num::NonZeroUsize, time::Instant};

use spx_ingest::{
    ParseLimits, PreviewPhase,
    events::{Catalog, EventContext},
    parsing_rules::{CompiledRule, builtin_definition},
    render_sample,
};

const AT_MS: i64 = 1_787_000_000_000;
const KAFKA: &str = "fd834b21-9f44-48c3-83cf-ddcaaa49dec3";
const SYSLOG: &str = "d441554c-7730-45c5-b9e7-90d917723df3";
const FIXTURES: &[(&str, &str, &str)] = &[
    (
        "kafka_http",
        KAFKA,
        include_str!("../schema/parsing_rules/testdata/skyeye/kafka-json/http-post-ipv6.input.log"),
    ),
    (
        "kafka_dns",
        KAFKA,
        include_str!(
            "../schema/parsing_rules/testdata/skyeye/kafka-json/dns-response-noerror.input.log"
        ),
    ),
    (
        "syslog_authentication",
        SYSLOG,
        include_str!("../schema/parsing_rules/testdata/skyeye/syslog-kv/login.input.log"),
    ),
];

fn main() {
    let limits = ParseLimits::for_message_limit(NonZeroUsize::new(65_536).unwrap());
    let catalog = Catalog::embedded().unwrap();
    for (name, script) in [("kafka_rule", KAFKA), ("syslog_rule", SYSLOG)] {
        let definition = builtin_definition(script.parse().unwrap()).unwrap();
        let start = Instant::now();
        for _ in 0..30 {
            black_box(CompiledRule::compile(black_box(&definition), &catalog, limits).unwrap());
        }
        println!(
            "{name}: compile_mean_ms={:.3}",
            start.elapsed().as_secs_f64() * 1_000.0 / 30.0
        );
    }

    for &(name, script, sample) in FIXTURES {
        let definition = builtin_definition(script.parse().unwrap()).unwrap();
        let rule = CompiledRule::compile(&definition, &catalog, limits).unwrap();
        let run = || {
            let result = render_sample(
                &catalog,
                &rule,
                black_box(sample),
                EventContext {
                    input_id: "fixture",
                    event_id: "",
                    vendor: "Fixture",
                    product: "Benchmark",
                    rule: None,
                    received_at_ms: AT_MS,
                },
                0,
                PreviewPhase::Events,
            );
            assert!(result.diagnostics.is_empty());
            assert_eq!(result.events.len(), 1);
            black_box(serde_json::to_vec(&result.events[0]).unwrap());
        };
        for _ in 0..1_000 {
            run();
        }
        let mut latencies = Vec::with_capacity(10_000);
        for _ in 0..10_000 {
            let start = Instant::now();
            run();
            latencies.push(start.elapsed().as_nanos() as f64 / 1_000.0);
        }
        latencies.sort_unstable_by(f64::total_cmp);
        println!(
            "{name}: bytes={} p50_us={:.3} p95_us={:.3} p99_us={:.3}",
            sample.len(),
            latencies[4_999],
            latencies[9_499],
            latencies[9_899],
        );
    }
}
