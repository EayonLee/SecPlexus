//! 使用内置 OCSF 目录在本机验证解析规则和样例。

use std::{
    error::Error,
    fs::File,
    io::{self, Read},
    num::NonZeroUsize,
    path::{Path, PathBuf},
    time::Duration,
};

use clap::Args;
use spx_ingest::{
    ParseError, ParseLimits, PreviewPhase, SampleResult,
    events::{Catalog, EventContext},
    parsing_rules::{CompiledRule, builtin_definition},
    render_sample,
};

#[derive(Args)]
pub(crate) struct CheckRule {
    #[arg(long, default_value = "65536")]
    sample_bytes: NonZeroUsize,
    #[arg(long)]
    received_at_ms: i64,
    /// 完整 RuleDefinition JSON。
    #[arg(long, required_unless_present = "builtin", conflicts_with = "builtin")]
    definition: Option<PathBuf>,
    /// 内置规则 UUID。
    #[arg(long)]
    builtin: Option<uuid::Uuid>,
    #[arg(required = true, num_args = 1..=50)]
    samples: Vec<PathBuf>,
}

pub(crate) fn check_rule(args: CheckRule) -> Result<bool, Box<dyn Error>> {
    let mut limits = ParseLimits::for_message_limit(args.sample_bytes);
    limits.execution_time = Duration::from_secs(1);
    let definition = if let Some(id) = args.builtin {
        builtin_definition(id).ok_or("Built-in rule not found")?
    } else {
        let path = args.definition.ok_or("Rule definition required")?;
        let source = read_text(&path, NonZeroUsize::new(1024 * 1024).unwrap())?
            .ok_or("Rule definition exceeds the byte limit")?;
        serde_json::from_str(&source)?
    };
    let catalog = Catalog::embedded()?;
    let rule = CompiledRule::compile(&definition, &catalog, limits)?;
    let context = EventContext {
        input_id: "preview",
        event_id: "",
        vendor: "SecPlexus",
        product: "Ingest preview",
        rule: None,
        received_at_ms: args.received_at_ms,
    };
    let mut results = Vec::with_capacity(args.samples.len());
    for (index, path) in args.samples.iter().enumerate() {
        let result = match read_text(path, args.sample_bytes)? {
            Some(sample) => render_sample(
                &catalog,
                &rule,
                &sample,
                context,
                index,
                PreviewPhase::Events,
            ),
            None => SampleResult {
                diagnostics: vec![serde_json::json!({"code": ParseError::MessageTooLarge})],
                ..SampleResult::default()
            },
        };
        results.push(result);
    }
    let verified = results.iter().all(|sample| sample.diagnostics.is_empty())
        && results.iter().any(|sample| !sample.events.is_empty());
    serde_json::to_writer_pretty(io::stdout().lock(), &results)?;
    Ok(verified)
}

fn read_text(path: &Path, limit: NonZeroUsize) -> io::Result<Option<String>> {
    let mut bytes = Vec::new();
    File::open(path)?
        .take((limit.get() as u64).saturating_add(1))
        .read_to_end(&mut bytes)?;
    if bytes.len() > limit.get() {
        return Ok(None);
    }
    String::from_utf8(bytes)
        .map(Some)
        .map_err(|error| io::Error::new(io::ErrorKind::InvalidData, error.utf8_error()))
}
