# Mote

Mote is a **local-first**, lightweight, self-hostable note-taking & multi-device sync platform packaged as a single pure-Go binary with an embedded web SPA.

## Architecture Highlights

- **Single Binary, Zero CGO**: Standard library `net/http` (Go 1.22+ `http.ServeMux`), `//go:embed` SPA hosting, pure-Go SQLite (`modernc.org/sqlite`) + PostgreSQL (`pgx/v5/stdlib`), and embedded `goose/v3` migrations.
- **Local-First Sync Engine**:
  - Monotonic transaction-ordered `server_seq` (`sync_cursor` counter row — immune to PostgreSQL sequence visibility inversion).
  - Field-level HLC LWW, atomic container placement (`placement_hlc` enforcing `Inbox` / `Folder` / `Database` mutual exclusion), two-phase `ResolveFolderTree` cycle breaking across alive + soft-deleted folders, and Add-Wins LWW-Element-Set for `multi_select` tags.
  - **Opaque CRDT Relay** for per-note Yjs updates, Edit-Wins dual-event revival, verified snapshot compaction with >80% shrink guard and 72-hour delayed update pruning.
  - **Real-time SSE Wake Stream** (`/api/v1/sync/stream`) with `X-Accel-Buffering: no` and 25-second `: keepalive` heartbeats.
- **Multi-Storage Content-Addressed Blobs (CAS)**:
  - Coexisting `local` and S3-compatible (`AWS S3`, `Cloudflare R2`, `MinIO`, `Aliyun OSS`) backends routed per blob via `blobs.storage_id`, with `read_only` historical backend support and zero-downtime `mote storage migrate`.
  - Streaming SHA-256 verification on `PUT /api/v1/blobs/{sha256}`, HTTP `Range` support, whitelisted `?thumb=w400|w800` thumbnails (`singleflight` + `semaphore(3)` + LRU disk cache), and grace-window tombstone GC.
- **Loopback-First Security Guardrails**:
  - Binds to `127.0.0.1:5230` by default with loopback `Host` DNS-rebinding guard, strict `Origin` allowlist (never `*`), mandatory `X-Mote-Device-Id` CSRF preflight header on all write requests, and prominent `[SECURITY WARNING]` banner when `MOTE_AUTH_MODE=none` on non-loopback addresses.

## Quick Start

### Local Binary

```bash
# Build frontend (optional) and backend binary
make build-web
make build

# Run locally (binds 127.0.0.1:5230, stores SQLite + blobs in ./data)
./bin/mote serve
```

### Docker Compose (SQLite + Local)

```bash
docker compose up -d
```

### Docker Compose (PostgreSQL + Multi-Storage S3/R2)

```bash
cp config.example.yaml config.yaml
# Edit config.yaml and docker-compose.pg-s3.yml credentials
docker compose -f docker-compose.pg-s3.yml up -d
```

## CLI Commands

```bash
mote serve [flags]                                    # Start HTTP + sync server
mote storage migrate --from local --to r2-prod \
  --concurrency 4 --verify-sha256 [--delete-source]   # Zero-downtime blob migration
mote healthcheck                                      # Probe local /readyz
mote version                                          # Print version info
```

## Configuration Precedence

`CLI Flags > MOTE_* Environment Variables > config.yaml > Defaults`

Key environment variables:
- `MOTE_ADDR` (default `127.0.0.1:5230`; `0.0.0.0:5230` in Docker)
- `MOTE_DATA` (default `./data`; `/var/opt/mote` in Docker)
- `MOTE_DB_DRIVER` (`sqlite` | `postgres`, default `sqlite`)
- `MOTE_DB_DSN`
- `MOTE_STORAGE_DEFAULT` (default `local`)
- `MOTE_S3_ENDPOINT`, `MOTE_S3_BUCKET`, `MOTE_S3_REGION`, `MOTE_S3_ACCESS_KEY`, `MOTE_S3_SECRET_KEY`, `MOTE_S3_PATH_STYLE`
- `MOTE_CONFIG` (optional YAML path for multiple named storage backends)
- `MOTE_AUTH_MODE` (`none` in MVP)
- `MOTE_CORS_ORIGINS` (comma-separated allowed origins)
- `MOTE_MAX_BLOB_MB` (default `50`)
- `MOTE_GC_GRACE_DAYS` (default `30`)
