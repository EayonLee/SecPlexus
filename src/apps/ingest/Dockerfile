FROM rust:1.95.0-bookworm@sha256:6258907abe69656e41cd992e0b705cdcfabcbbe3db374f92ed2d47121282d4a1 AS builder
RUN apt-get update && apt-get install -y --no-install-recommends cmake pkg-config libssl-dev && rm -rf /var/lib/apt/lists/*
WORKDIR /build
COPY Cargo.toml Cargo.lock rust-toolchain.toml ./
COPY .cargo/ ./.cargo/
COPY src/packages/contracts/ ./src/packages/contracts/
COPY src/packages/rust/ ./src/packages/rust/
COPY src/apps/ingest/ ./src/apps/ingest/
RUN cargo build --release --locked -p spx-ingest --bin ingest

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates libssl3 wget && rm -rf /var/lib/apt/lists/* \
    && groupadd --system spx && useradd --system --gid spx --shell /usr/sbin/nologin spx
COPY --from=builder /build/target/release/ingest /usr/local/bin/ingest
# 容器默认对服务网络监听，日志由容器运行时收集。部署可覆盖这两项。
ENV SPX_INGEST_BIND_HOST=0.0.0.0 \
    SPX_INGEST_LOG_FILE=""
USER spx
ENTRYPOINT ["/usr/local/bin/ingest"]
CMD ["serve"]
