FROM golang:1.27.3-alpine@sha256:d200d2dd76b03a99b52651fd1325aff7dcd35422c35c01bac56571b0507f3deb AS service
WORKDIR /source
COPY go.mod go.sum ./
RUN go mod download
COPY src/packages/go ./src/packages/go
COPY src/apps/ingest ./src/apps/ingest
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -p 2 -trimpath -o /out/ingest ./src/apps/ingest/cmd

FROM rust:1.95.0-bookworm@sha256:6258907abe69656e41cd992e0b705cdcfabcbbe3db374f92ed2d47121282d4a1 AS runner
WORKDIR /source
COPY src/packages/rust/ ./
RUN cargo build --locked --release -p spx-vrl-runner --bin ingest-vrl \
    && install -D -m 0755 --strip target/release/ingest-vrl /out/ingest-vrl \
    && cargo clean && rm -rf "$CARGO_HOME/registry"

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates wget && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 spx && useradd --system --uid 10001 --gid spx --shell /usr/sbin/nologin spx
WORKDIR /app
COPY src/apps/ingest/config.yaml ./config.yaml
COPY --from=service /out/ingest /usr/local/bin/ingest
COPY --from=runner /out/ingest-vrl /usr/local/bin/ingest-vrl
# 同一镜像支持 API 和独立归档进程。容器日志由运行时轮转。
ENV SPX_INGEST_BIND_HOST=0.0.0.0 \
    SPX_INGEST_LOG_FILE=""
USER spx
ENTRYPOINT ["/usr/local/bin/ingest"]
CMD ["serve"]
