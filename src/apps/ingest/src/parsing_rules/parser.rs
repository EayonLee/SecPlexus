//! 解析执行器的输入、预算、候选结果及类型分发。

use std::{num::NonZeroUsize, time::Duration};

use serde::Serialize;
use serde_json::Value;
use thiserror::Error;

use super::{ParserDefinition, vrl::VrlParser};
/// 编译器报告的源码位置。只向能读取该规则源码的调用方返回。
#[derive(Debug, PartialEq, Eq, Serialize)]
pub struct CompileDiagnostic {
    /// 解析器提供的诊断编号。
    pub code: usize,
    /// 从 1 开始的行号。
    pub line: usize,
    /// 从 1 开始的 UTF-16 列号，供编辑器定位。
    pub column: usize,
    /// 提供给规则编辑者的诊断消息。
    pub message: String,
}

/// 解析器无法准备执行时的统一错误。
#[derive(Debug, Error, PartialEq, Eq)]
pub enum CompileError {
    /// 解析脚本超过源文本字节限制。
    #[error("Parser source exceeds the byte limit")]
    ScriptTooLarge,
    /// 解析器拒绝源码并报告具体位置。
    #[error("Could not compile parser source")]
    InvalidScript(Vec<CompileDiagnostic>),
}

impl CompileError {
    /// 返回编译诊断，超过字节上限时没有源码位置。
    pub fn diagnostics(&self) -> &[CompileDiagnostic] {
        match self {
            Self::ScriptTooLarge => &[],
            Self::InvalidScript(diagnostics) => diagnostics,
        }
    }
}

/// 限制单条日志的脚本大小、执行期限和结果规模。
#[derive(Clone, Copy)]
pub struct ParseLimits {
    /// 文本解析脚本 UTF-8 字节上限。
    pub script_bytes: NonZeroUsize,
    /// 原始日志 UTF-8 字节上限。
    pub message_bytes: NonZeroUsize,
    /// 序列化后全部解析候选的总字节上限。
    pub output_bytes: NonZeroUsize,
    /// 单条原始日志可输出的候选数量上限。
    pub output_events: NonZeroUsize,
    /// 单条日志执行的协作式时间预算。
    pub execution_time: Duration,
}

impl ParseLimits {
    /// 在线接收和管理预览共用脚本、执行时间及输出限制，报文大小由入口提供。
    pub fn for_message_limit(message_bytes: NonZeroUsize) -> Self {
        Self {
            script_bytes: NonZeroUsize::new(64 * 1024).unwrap(),
            message_bytes,
            output_bytes: NonZeroUsize::new(256 * 1024).unwrap(),
            output_events: NonZeroUsize::new(50).unwrap(),
            execution_time: Duration::from_millis(100),
        }
    }
}

/// 针对整个报文的稳定解析失败码。
#[derive(Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum ParseError {
    /// 报文超过输入预算。
    MessageTooLarge,
    /// 当前接入规则需要 UTF-8，但记录包含无效字节。
    InvalidEncoding,
    /// 执行超过时间预算，调用方依据协议决定是否重试。
    ExecutionInterrupted,
    /// 脚本运行中止或返回错误。
    ExecutionFailed,
    /// 脚本返回空数组。
    EmptyOutput,
    /// 根值无法作为一条或多条解析候选处理。
    InvalidOutput,
    /// 结果数组超过候选数量预算。
    TooManyEvents,
    /// 序列化结果超过输出预算。
    OutputTooLarge,
}

/// 单个候选的解析结果，数组中的坏项保留相对位置。
#[derive(Debug, PartialEq)]
pub enum ParseOutcome {
    /// 供规则补充和映射的候选 JSON 对象。
    Candidate(Value),
    /// 数组成员不是有效的 JSON 对象。
    InvalidCandidate,
}

/// 按解析器定义准备的可复用执行器。
pub struct CompiledParser(Engine);

enum Engine {
    Vrl(VrlParser),
}

impl CompiledParser {
    /// 通过定义中的类型标记选择实际实现，编译一次后处理多条报文。
    pub fn compile(
        definition: &ParserDefinition,
        limits: ParseLimits,
    ) -> Result<Self, CompileError> {
        match definition {
            ParserDefinition::Vrl { source } => VrlParser::compile(source, limits)
                .map(Engine::Vrl)
                .map(Self),
        }
    }

    /// 解析已经分帧的原始报文。结果按上游返回的位置排列。
    pub fn parse(
        &self,
        message: &str,
        received_at_ms: i64,
    ) -> Result<Vec<ParseOutcome>, ParseError> {
        match &self.0 {
            Engine::Vrl(parser) => parser.parse(message, received_at_ms),
        }
    }
}
