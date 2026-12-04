use std::num::NonZeroUsize;
use std::time::Duration;

use serde_json::json;
use spx_ingest::{
    ParseError, ParseLimits,
    parsing_rules::{CompileError, CompiledParser, ParseOutcome, ParserDefinition},
};

fn compile(source: &str, limits: ParseLimits) -> Result<CompiledParser, CompileError> {
    CompiledParser::compile(
        &ParserDefinition::Vrl {
            source: source.to_owned(),
        },
        limits,
    )
}

fn limits() -> ParseLimits {
    ParseLimits {
        script_bytes: NonZeroUsize::new(64 * 1024).unwrap(),
        message_bytes: NonZeroUsize::new(64 * 1024).unwrap(),
        output_bytes: NonZeroUsize::new(256 * 1024).unwrap(),
        output_events: NonZeroUsize::new(50).unwrap(),
        execution_time: Duration::from_secs(1),
    }
}

#[test]
fn emits_root_events_in_order_and_preserves_large_integers() {
    let script = ". = parse_json!(.message)\n42";
    let rule = compile(script, limits()).unwrap();
    let results = rule
        .parse(
            r#"[{"class_uid":0,"counter":9007199254740993},3,{"class_uid":0}]"#,
            0,
        )
        .unwrap();
    assert_eq!(results.len(), 3);
    assert_eq!(
        results[0],
        ParseOutcome::Candidate(json!({"class_uid":0,"counter":9007199254740993_i64}))
    );
    assert_eq!(results[1], ParseOutcome::InvalidCandidate);
    assert_eq!(results[2], ParseOutcome::Candidate(json!({"class_uid":0})));
}

#[test]
fn accepts_only_complete_messages_that_fit_the_configured_limit() {
    let mut sizing = limits();
    sizing.message_bytes = NonZeroUsize::new(6).unwrap();
    let rule = compile(". = { \"payload\": .message }", sizing).unwrap();
    assert_eq!(
        rule.parse("你好", 0).unwrap(),
        [ParseOutcome::Candidate(json!({"payload":"你好"}))]
    );
    assert_eq!(
        rule.parse("你好!", 0).unwrap_err(),
        ParseError::MessageTooLarge
    );
}

#[test]
fn rejects_empty_or_oversized_output_as_a_whole() {
    let mut sizing = limits();
    sizing.output_events = NonZeroUsize::new(1).unwrap();
    sizing.output_bytes = NonZeroUsize::new(16).unwrap();
    let rule = compile(". = parse_json!(.message)", sizing).unwrap();
    assert_eq!(rule.parse("[]", 0).unwrap_err(), ParseError::EmptyOutput);
    assert_eq!(
        rule.parse("[{},{}]", 0).unwrap_err(),
        ParseError::TooManyEvents
    );
    assert_eq!(
        rule.parse(r#"{"data":"0123456789"}"#, 0).unwrap_err(),
        ParseError::OutputTooLarge
    );
}

#[test]
fn exposes_compile_location_and_excludes_environment_access() {
    let error = compile(". = {}\n.message = get_env_var!(\"HOME\")", limits())
        .err()
        .unwrap();
    assert!(
        error
            .diagnostics()
            .iter()
            .any(|issue| issue.line == 2 && issue.column > 0)
    );
}

#[test]
fn reports_interrupted_execution() {
    let mut sizing = limits();
    sizing.execution_time = Duration::ZERO;
    let rule = compile(". = {}", sizing).unwrap();
    assert_eq!(
        rule.parse("{}", 0).unwrap_err(),
        ParseError::ExecutionInterrupted
    );
}
