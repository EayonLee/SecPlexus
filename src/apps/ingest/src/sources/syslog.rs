//! Syslog 监听、线协议拆帧及报文大小边界。

use std::{io, sync::Arc, time::Duration};

use tokio::{
    io::{AsyncBufReadExt, AsyncReadExt, BufReader},
    net::{TcpListener, TcpStream, UdpSocket},
    sync::{Semaphore, watch},
    task::JoinSet,
};

use super::Failure;
use crate::inputs::{ActiveInput, Receiver};

pub(super) async fn run(
    input: ActiveInput,
    receiver: Receiver,
    host: &str,
    cap: usize,
    connections: Arc<Semaphore>,
    mut stop: watch::Receiver<bool>,
) -> Result<(), Failure> {
    let port = input.configuration["port"]
        .as_u64()
        .and_then(|value| u16::try_from(value).ok())
        .ok_or("Invalid Syslog port")?;
    let endpoint = (host, port);
    let udp = UdpSocket::bind(endpoint).await?;
    let tcp = TcpListener::bind(endpoint).await?;
    let input = Arc::new(input);
    let mut bytes = vec![0; 65_536];
    let mut clients = JoinSet::new();
    loop {
        tokio::select! {
            _ = stop.changed() => break,
            _ = clients.join_next(), if !clients.is_empty() => {}
            packet = udp.recv_from(&mut bytes) => {
                let (length,_) = packet?;
                ingest_syslog(&receiver,&input,&bytes[..length],cap).await;
            }
            stream = tcp.accept() => {
                let (stream,_) = stream?;
                if let Ok(permit) = connections.clone().try_acquire_owned() {
                    let input = input.clone();
                    let receiver = receiver.clone();
                    let stop = stop.clone();
                    clients.spawn(async move {
                        let _permit = permit;
                        read_syslog(stream,input,receiver,cap,stop).await;
                    });
                }
            }
        }
    }
    // Stop accepting before waiting for connections that may still be publishing.
    // The source supervisor owns the shutdown deadline.
    drop(tcp);
    drop(udp);
    while clients.join_next().await.is_some() {}
    Ok(())
}

async fn read_syslog(
    stream: TcpStream,
    input: Arc<ActiveInput>,
    receiver: Receiver,
    cap: usize,
    mut stop: watch::Receiver<bool>,
) {
    let mut reader = BufReader::new(stream);
    while !*stop.borrow() {
        let result = tokio::select! {
            _ = stop.changed() => return,
            result = tokio::time::timeout(Duration::from_secs(120), frame(&mut reader,cap)) => result
        };
        match result {
            Ok(Ok(Some(frame))) => ingest_syslog(&receiver, &input, &frame, cap).await,
            Ok(Err(error))
                if matches!(
                    error.kind(),
                    io::ErrorKind::InvalidData | io::ErrorKind::InvalidInput
                ) =>
            {
                receiver.syslog_discarded(input.id, "syslog_invalid_frame");
                let _ = receiver
                    .rejected_wire(input.id, "message_too_large_or_invalid_frame")
                    .await;
                if error.kind() == io::ErrorKind::InvalidInput {
                    return;
                }
            }
            _ => return,
        }
    }
}

async fn frame(
    reader: &mut (impl tokio::io::AsyncBufRead + Unpin),
    cap: usize,
) -> io::Result<Option<Vec<u8>>> {
    let mut prefix = Vec::new();
    let Some(&first) = reader.fill_buf().await?.first() else {
        return Ok(None);
    };
    if first.is_ascii_digit() {
        while prefix.len() <= 10 {
            let next = reader.read_u8().await?;
            if next == b' ' {
                let length = std::str::from_utf8(&prefix)
                    .ok()
                    .and_then(|value| value.parse::<usize>().ok())
                    .filter(|length| *length > 0)
                    .ok_or(io::ErrorKind::InvalidInput)?;
                if length > cap {
                    // The count still gives a trustworthy boundary. Drain without allocating it.
                    tokio::io::copy(&mut reader.take(length as u64), &mut tokio::io::sink())
                        .await?;
                    return Err(io::ErrorKind::InvalidData.into());
                }
                let mut frame = vec![0; length];
                reader.read_exact(&mut frame).await?;
                return Ok(Some(frame));
            }
            if !next.is_ascii_digit() {
                return Err(io::ErrorKind::InvalidInput.into());
            }
            prefix.push(next);
        }
        return Err(io::ErrorKind::InvalidInput.into());
    }
    let mut oversized = false;
    loop {
        let available = reader.fill_buf().await?;
        if available.is_empty() {
            return if oversized {
                Err(io::ErrorKind::InvalidData.into())
            } else {
                Ok(None)
            };
        }
        let line_break = available.iter().position(|byte| *byte == b'\n');
        let end = line_break.unwrap_or(available.len());
        oversized |= prefix.len().saturating_add(end) > cap.saturating_add(1);
        if !oversized {
            prefix.extend_from_slice(&available[..end]);
        }
        reader.consume(end + usize::from(line_break.is_some()));
        if line_break.is_some() {
            if prefix.last() == Some(&b'\r') {
                prefix.pop();
            }
            if oversized || prefix.len() > cap {
                return Err(io::ErrorKind::InvalidData.into());
            }
            return Ok(Some(prefix));
        }
    }
}

async fn ingest_syslog(receiver: &Receiver, input: &ActiveInput, bytes: &[u8], cap: usize) {
    if bytes.len() > cap {
        receiver.syslog_discarded(input.id, "syslog_message_too_large");
        let _ = receiver.rejected_wire(input.id, "message_too_large").await;
    } else if let Err(error) = receiver.receive(input, bytes.to_vec()).await {
        let reason = match error {
            crate::inputs::ReceiveError::Busy => "syslog_busy",
            crate::inputs::ReceiveError::Publish => "syslog_publish_failed",
            _ => "syslog_rule_unavailable",
        };
        receiver.syslog_discarded(input.id, reason);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn discards_only_the_oversized_frame_and_reads_the_next_frame() {
        for wire in [b"7 too-big2 ok".as_slice(), b"<134> too big\n<1>x\r\n"] {
            let mut reader = BufReader::with_capacity(3, wire);
            assert!(frame(&mut reader, 4).await.is_err());
            assert!(frame(&mut reader, 4).await.unwrap().is_some());
            assert!(frame(&mut reader, 4).await.unwrap().is_none());
        }
    }
}
