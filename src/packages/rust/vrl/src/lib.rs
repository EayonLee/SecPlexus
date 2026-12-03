//! Vector VRL 的编译诊断与协作式执行。
#![deny(missing_docs)]

use std::ops::ControlFlow;
use std::time::{Duration, Instant};

use serde::Serialize;
use thiserror::Error;
use vrl::compiler::Program;
use vrl::compiler::runtime::{Runtime, Terminate};

pub use vrl::compiler::{TargetValue, TimeZone};
pub use vrl::value::Value;

/// 可定位到脚本编辑器的编译诊断。
#[derive(Debug, PartialEq, Eq, Serialize)]
pub struct CompileDiagnostic {
    /// 上游 VRL 诊断编号。
    pub code: usize,
    /// 行号，从 1 开始。
    pub line: usize,
    /// UTF-16 列号，从 1 开始。
    pub column: usize,
    /// 上游 VRL 诊断内容。只应用于有权读取该脚本的调用方。
    pub message: String,
}

/// 脚本大小不合规或编译失败。
#[derive(Debug, Error, PartialEq, Eq)]
pub enum CompileError {
    /// 脚本超过调用方的 UTF-8 字节限制。
    #[error("VRL source exceeds the byte limit")]
    ScriptTooLarge,
    /// 上游编译器报告的错误位置和消息。
    #[error("VRL compilation failed")]
    InvalidScript(Vec<CompileDiagnostic>),
}

impl CompileError {
    /// 返回已定位的脚本诊断，纯大小错误返回空列表。
    pub fn diagnostics(&self) -> &[CompileDiagnostic] {
        match self {
            Self::ScriptTooLarge => &[],
            Self::InvalidScript(diagnostics) => diagnostics,
        }
    }
}

/// 执行阶段可安全分类的错误。
#[derive(Debug, Error, PartialEq, Eq)]
pub enum ExecuteError {
    /// 执行超过调用方提供的协作式时间预算。
    #[error("VRL execution deadline exceeded")]
    Interrupted,
    /// 脚本终止或抛出运行错误。
    #[error("VRL execution failed")]
    Failed,
}

/// 可在多个独立运行目标上执行的已编译程序。
pub struct VrlProgram(Program);

impl VrlProgram {
    /// 对有字节上限的源码编译，仅启用调用方授权的标准库函数。
    pub fn compile(
        source: &str,
        max_source_bytes: std::num::NonZeroUsize,
        allowed_functions: &[&str],
    ) -> Result<Self, CompileError> {
        if source.len() > max_source_bytes.get() {
            return Err(CompileError::ScriptTooLarge);
        }
        let functions: Vec<_> = vrl::stdlib::all()
            .into_iter()
            .filter(|function| allowed_functions.contains(&function.identifier()))
            .collect();
        let result = vrl::compiler::compile(source, &functions).map_err(|errors| {
            CompileError::InvalidScript(
                errors
                    .iter()
                    .map(|error| {
                        let prefix = error
                            .labels
                            .iter()
                            .find(|label| label.primary)
                            .or_else(|| error.labels.first())
                            .and_then(|label| source.get(..label.span.start()))
                            .unwrap_or_default();
                        let line = prefix.bytes().filter(|byte| *byte == b'\n').count() + 1;
                        let last_line = prefix.rsplit('\n').next().unwrap_or_default();

                        CompileDiagnostic {
                            code: error.code,
                            line,
                            column: last_line.encode_utf16().count() + 1,
                            message: error.message.clone(),
                        }
                    })
                    .collect(),
            )
        })?;

        Ok(Self(result.program))
    }

    /// Runs the program against the caller's target with a cooperative deadline.
    pub fn execute(
        &self,
        target: &mut TargetValue,
        timezone: &TimeZone,
        execution_time: Duration,
    ) -> Result<(), ExecuteError> {
        let started = Instant::now();
        Runtime::default()
            .resolve_with_control(target, &self.0, timezone, &mut || {
                if started.elapsed() >= execution_time {
                    ControlFlow::Break(())
                } else {
                    ControlFlow::Continue(())
                }
            })
            .map_err(|error| match error {
                Terminate::Interrupted => ExecuteError::Interrupted,
                Terminate::Abort(_) | Terminate::Error(_) => ExecuteError::Failed,
            })?;
        if started.elapsed() >= execution_time {
            return Err(ExecuteError::Interrupted);
        }
        Ok(())
    }
}
