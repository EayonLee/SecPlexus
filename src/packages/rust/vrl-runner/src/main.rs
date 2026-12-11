//! 通过长度前缀消息为 Ingest 提供本地 VRL 编译和执行。
use std::{
    collections::VecDeque,
    io::{self, BufReader, Read, Write},
    num::NonZeroUsize,
    str,
};

use base64::{Engine as _, engine::general_purpose::STANDARD};
use serde::Deserialize;
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use spx_vrl_runner::{
    CompileError, ENGINE_VERSION, PROTOCOL_VERSION, ParseError, ParseLimits, VrlParser,
};

const MAX_INPUT: usize = 128 * 1024 * 1024;
const MAX_FRAME: usize = MAX_INPUT.div_ceil(3) * 4 + 128 * 1024;
const MAX_BATCH: usize = 16;
const CACHE_ENTRIES: usize = 128;

#[derive(Deserialize)]
#[serde(tag = "op", rename_all = "snake_case", deny_unknown_fields)]
enum Request {
    Hello,
    Compile {
        source: String,
        message_limit: NonZeroUsize,
    },
    Execute {
        program: String,
        records: Vec<Record>,
    },
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Record {
    message: String,
    received_at_ms: i64,
}

struct Program {
    id: String,
    parser: VrlParser,
}

fn request(programs: &mut VecDeque<Program>, request: Request) -> Value {
    match request {
        Request::Hello => json!({"protocol": PROTOCOL_VERSION, "engine": ENGINE_VERSION}),
        Request::Compile {
            source,
            message_limit,
        } => {
            if message_limit.get() > MAX_INPUT {
                return json!({"error": "invalid_request"});
            }
            let mut hash = Sha256::new();
            hash.update(message_limit.get().to_string());
            hash.update([0]);
            hash.update(source.as_bytes());
            let id = format!("{:x}", hash.finalize());

            if let Some(index) = programs.iter().position(|program| program.id == id) {
                let entry = programs.remove(index).expect("cache index exists");
                programs.push_front(entry);
                return json!({"program": id});
            }
            match VrlParser::compile(&source, ParseLimits::for_message_limit(message_limit)) {
                Ok(parser) => {
                    if programs.len() == CACHE_ENTRIES {
                        programs.pop_back();
                    }
                    programs.push_front(Program {
                        id: id.clone(),
                        parser,
                    });
                    json!({"program": id})
                }
                Err(CompileError::ScriptTooLarge) => json!({"error": "script_too_large"}),
                Err(CompileError::InvalidScript(diagnostics)) => {
                    json!({"error": "invalid_script", "diagnostics": diagnostics})
                }
            }
        }
        Request::Execute { program, records } => {
            if records.is_empty() || records.len() > MAX_BATCH {
                return json!({"error": "invalid_request"});
            }
            let Some(index) = programs.iter().position(|entry| entry.id == program) else {
                return json!({"error": "program_evicted"});
            };
            let entry = programs.remove(index).expect("cache index exists");
            let values: Vec<_> = records
                .into_iter()
                .map(|record| {
                    let Ok(bytes) = STANDARD.decode(record.message) else {
                        return json!({"error": "invalid_request"});
                    };
                    let result = str::from_utf8(&bytes)
                        .map_err(|_| ParseError::InvalidEncoding)
                        .and_then(|message| entry.parser.parse(message, record.received_at_ms));
                    match result {
                        Ok(candidates) => json!({"candidates": candidates}),
                        Err(error) => json!({"error": error}),
                    }
                })
                .collect();
            programs.push_front(entry);
            json!({"records": values})
        }
    }
}

fn run(input: &mut impl Read, output: &mut impl Write) -> io::Result<()> {
    let mut programs = VecDeque::new();
    loop {
        let mut header = [0; 4];
        if input.read(&mut header[..1])? == 0 {
            return Ok(());
        }
        input.read_exact(&mut header[1..])?;
        let size = u32::from_be_bytes(header) as usize;
        if size == 0 || size > MAX_FRAME {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "invalid frame size",
            ));
        }
        let mut frame = vec![0; size];
        input.read_exact(&mut frame)?;
        let reply = match serde_json::from_slice(&frame) {
            Ok(message) => request(&mut programs, message),
            Err(_) => json!({"error": "invalid_request"}),
        };
        let bytes = serde_json::to_vec(&reply)?;
        let size = u32::try_from(bytes.len()).map_err(io::Error::other)?;
        output.write_all(&size.to_be_bytes())?;
        output.write_all(&bytes)?;
        output.flush()?;
    }
}

fn main() -> io::Result<()> {
    run(
        &mut BufReader::new(io::stdin().lock()),
        &mut io::stdout().lock(),
    )
}
