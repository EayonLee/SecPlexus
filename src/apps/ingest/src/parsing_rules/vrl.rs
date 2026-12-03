//! 将日志报文接入官方 VRL 编译器和运行时。

use std::io::{self, Write};

use serde_json::json;
use spx_vrl::{ExecuteError, TargetValue, TimeZone, Value, VrlProgram};

use super::parser::{CompileDiagnostic, CompileError, ParseError, ParseLimits, ParseOutcome};

const PARSING_FUNCTIONS: &[&str] = &[
    "compact",
    "decode_base64",
    "del",
    "downcase",
    "ends_with",
    "exists",
    "for_each",
    "get",
    "ip_to_ipv6",
    "is_array",
    "is_integer",
    "is_null",
    "is_object",
    "is_string",
    "join",
    "length",
    "match",
    "merge",
    "parse_csv",
    "parse_json",
    "parse_key_value",
    "parse_regex",
    "parse_syslog",
    "parse_timestamp",
    "parse_url",
    "push",
    "split",
    "starts_with",
    "string",
    "strip_whitespace",
    "to_int",
    "to_string",
    "to_unix_timestamp",
    "upcase",
];

/// 已编译、可重复执行的日志解析规则。
pub(super) struct VrlParser {
    program: VrlProgram,
    limits: ParseLimits,
}

impl VrlParser {
    /// 使用 Ingest 允许的 VRL 函数编译脚本。
    pub(super) fn compile(source: &str, limits: ParseLimits) -> Result<Self, CompileError> {
        let program = VrlProgram::compile(source, limits.script_bytes, PARSING_FUNCTIONS).map_err(
            |error| match error {
                spx_vrl::CompileError::ScriptTooLarge => CompileError::ScriptTooLarge,
                spx_vrl::CompileError::InvalidScript(diagnostics) => CompileError::InvalidScript(
                    diagnostics
                        .into_iter()
                        .map(|diagnostic| CompileDiagnostic {
                            code: diagnostic.code,
                            line: diagnostic.line,
                            column: diagnostic.column,
                            message: diagnostic.message,
                        })
                        .collect(),
                ),
            },
        )?;
        Ok(Self { program, limits })
    }

    /// 以 UTC 接收毫秒和原始报文执行规则，返回按原顺序排列的候选项。
    pub(super) fn parse(
        &self,
        message: &str,
        received_at_ms: i64,
    ) -> Result<Vec<ParseOutcome>, ParseError> {
        if message.len() > self.limits.message_bytes.get() {
            return Err(ParseError::MessageTooLarge);
        }

        let mut target = TargetValue {
            value: json!({ "message": message }).into(),
            metadata: json!({ "received_at": received_at_ms }).into(),
            secrets: Default::default(),
        };
        let timezone = TimeZone::parse("UTC").expect("UTC exists in the IANA time zone database");
        self.program
            .execute(&mut target, &timezone, self.limits.execution_time)
            .map_err(|error| match error {
                ExecuteError::Interrupted => ParseError::ExecutionInterrupted,
                ExecuteError::Failed => ParseError::ExecutionFailed,
            })?;

        match &target.value {
            Value::Array(values) if values.is_empty() => return Err(ParseError::EmptyOutput),
            Value::Array(values) if values.len() > self.limits.output_events.get() => {
                return Err(ParseError::TooManyEvents);
            }
            Value::Array(_) | Value::Object(_) => {}
            _ => return Err(ParseError::InvalidOutput),
        }

        // The limit applies to the serialized root. The runtime may allocate before this boundary.
        let mut remaining = self.limits.output_bytes.get();
        serde_json::to_writer(BudgetWriter(&mut remaining), &target.value).map_err(|error| {
            if error.is_io() {
                ParseError::OutputTooLarge
            } else {
                ParseError::InvalidOutput
            }
        })?;

        let candidates = match target.value {
            Value::Object(_) => vec![target.value],
            Value::Array(values) => values,
            _ => return Err(ParseError::InvalidOutput),
        };
        candidates
            .into_iter()
            .map(|value| match value {
                Value::Object(_) => value
                    .try_into()
                    .map(ParseOutcome::Candidate)
                    .map_err(|_| ParseError::InvalidOutput),
                _ => Ok(ParseOutcome::InvalidCandidate),
            })
            .collect()
    }
}

struct BudgetWriter<'a>(&'a mut usize);

impl Write for BudgetWriter<'_> {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        *self.0 = self
            .0
            .checked_sub(bytes.len())
            .ok_or_else(|| io::Error::other("Output limit exceeded"))?;
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}
