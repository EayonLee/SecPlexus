//! 结构化运维日志与 Go slog 共用顶层关联字段。

use std::{fmt, io};

use chrono::{SecondsFormat, Utc};
use serde::{Serializer, ser::SerializeMap};
use tracing::{Event, Subscriber};
use tracing_serde::SerdeMapVisitor;
use tracing_subscriber::fmt::{FmtContext, FormatEvent, FormatFields, format::Writer};

pub(super) struct ServiceJson(pub(super) &'static str);

impl<S, N> FormatEvent<S, N> for ServiceJson
where
    S: Subscriber + for<'a> tracing_subscriber::registry::LookupSpan<'a>,
    N: for<'a> FormatFields<'a> + 'static,
{
    fn format_event(
        &self,
        _: &FmtContext<'_, S, N>,
        mut out: Writer<'_>,
        event: &Event<'_>,
    ) -> fmt::Result {
        let mut json = serde_json::Serializer::new(WriteAdaptor(&mut out));
        let mut map = json.serialize_map(None).map_err(|_| fmt::Error)?;
        map.serialize_entry(
            "time",
            &Utc::now().to_rfc3339_opts(SecondsFormat::Micros, true),
        )
        .map_err(|_| fmt::Error)?;
        map.serialize_entry("level", event.metadata().level().as_str())
            .map_err(|_| fmt::Error)?;
        map.serialize_entry("service", self.0)
            .map_err(|_| fmt::Error)?;
        let mut fields = SerdeMapVisitor::new(map);
        event.record(&mut fields);
        fields.finish().map_err(|_| fmt::Error)?;
        writeln!(out)
    }
}

// tracing 的输出是 fmt::Write，serde_json 需要 io::Write。JSON serializer 的所有数据都是 UTF-8。
struct WriteAdaptor<'a, 'writer>(&'a mut Writer<'writer>);

impl io::Write for WriteAdaptor<'_, '_> {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        let text = std::str::from_utf8(bytes).map_err(io::Error::other)?;
        self.0.write_str(text).map_err(io::Error::other)?;
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}
