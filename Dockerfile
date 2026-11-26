# Stage 1: Build Frontend SPA (when web/package.json exists)
FROM node:22-alpine AS web-builder
WORKDIR /src/web
RUN corepack enable
COPY web/ ./
RUN if [ -f package.json ]; then \
      pnpm install --frozen-lockfile && pnpm build; \
    else \
      mkdir -p dist && touch dist/.gitkeep; \
    fi

# Stage 2: Build pure-Go static binary (CGO_ENABLED=0)
FROM golang:1.24-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /src/web/dist ./web/dist
ARG VERSION=0.1.0
ARG COMMIT=none
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/mote ./cmd/mote

# Stage 3: Minimal Alpine runtime with non-root UID/GID 10001 and automatic data dir chown
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata su-exec && \
    addgroup -g 10001 -S mote && \
    adduser -u 10001 -S -G mote -h /var/opt/mote mote && \
    mkdir -p /var/opt/mote && \
    chown -R 10001:10001 /var/opt/mote

COPY --from=go-builder /out/mote /usr/local/bin/mote

# Entrypoint fixes volume permissions on /var/opt/mote when started as root, then drops to 10001:10001.
RUN cat <<'EOF' > /usr/local/bin/docker-entrypoint.sh
#!/bin/sh
set -e
DATA_DIR="${MOTE_DATA:-/var/opt/mote}"
if [ "$(id -u)" = "0" ]; then
    mkdir -p "$DATA_DIR"
    chown -R 10001:10001 "$DATA_DIR"
    exec su-exec 10001:10001 /usr/local/bin/mote "$@"
fi
exec /usr/local/bin/mote "$@"
EOF
RUN chmod +x /usr/local/bin/docker-entrypoint.sh

ENV MOTE_ADDR="0.0.0.0:5230" \
    MOTE_DATA="/var/opt/mote" \
    MOTE_DB_DRIVER="sqlite" \
    MOTE_STORAGE_DEFAULT="local" \
    MOTE_AUTH_MODE="none"

VOLUME ["/var/opt/mote"]
EXPOSE 5230

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/usr/local/bin/mote", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["serve"]
