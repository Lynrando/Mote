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

All CLI commands share the same single `mote` binary and connect to `MOTE_SERVER` / `--server` (default `http://127.0.0.1:5230`, optional `--token` / `MOTE_TOKEN`, `--json` for machine-readable output). Every CLI write generates real Tiptap v3-compatible Yjs v1 `Y.XmlFragment("content")` updates and broadcasts SSE events so open browser tabs refresh immediately.

### Server & Operations

```bash
mote serve [flags]                                    # Start HTTP, sync & Streamable HTTP /mcp server
mote storage migrate --from local --to r2-prod \
  --concurrency 4 --verify-sha256 [--delete-source]   # Zero-downtime blob migration
mote healthcheck                                      # Probe local /readyz
mote version                                          # Print version info
```

### User Notes CLI

```bash
# Quick capture (positional args, inline #tags, or stdin pipe)
mote add "Buy milk & coffee #todo" --pin
mote add --title "Sprint Plan" --folder "Work/Backend" --tag go,mcp --file ./plan.md
echo "Captured from pipe #inbox" | mote add

# Append paragraphs or Markdown blocks to an existing note (accepts short UUID prefix)
mote append 0195a3bc "Follow-up item #done"
echo "- Extra checklist item" | mote append 0195a3bc

# List, inspect, and search notes
mote ls [--inbox | --folder Work | --tag mcp | --pinned | --db | --trash] [--limit 20] [--json]
mote show 0195a3bc [--json]
mote search "sprint" --folder Work --tag go [--json]

# Organize notes & folders
mote mv 0195a3bc --folder "Work/Backend"    # or --inbox / --db
mote tag 0195a3bc --add urgent,v1 --rm todo
mote pin 0195a3bc && mote unpin 0195a3bc
mote rm 0195a3bc && mote restore 0195a3bc

mote folder ls [--json]
mote folder create "Backend" --parent "Work" --icon "💻"
mote folder rm "Work/Backend"               # Non-cascading soft delete

# Export full workspace (Markdown + YAML Frontmatter + CAS attachments) to .zip
mote export --out ./mote-backup.zip
```

## REST Quick-Capture API (Scripts & iOS Shortcuts)

All write requests require an `X-Mote-Device-Id` header (CSRF guard).

```bash
# Create a quick note in Inbox (auto-extracts inline #tags & initializes real Yjs content)
curl -X POST http://127.0.0.1:5230/api/v1/notes \
  -H "Content-Type: application/json" \
  -H "X-Mote-Device-Id: ios-shortcut-01" \
  -d '{"title":"Quick Idea","content":"Build a CLI & MCP server #mote","tags":["idea"]}'

# Append to a note by full ID or unique short prefix
curl -X POST http://127.0.0.1:5230/api/v1/notes/0195a3bc/append \
  -H "Content-Type: application/json" \
  -H "X-Mote-Device-Id: ios-shortcut-01" \
  -d '{"text":"- Shipped Streamable HTTP /mcp"}'

# Search & list notes, folders, tags
curl "http://127.0.0.1:5230/api/v1/notes?q=mcp&limit=10"
curl "http://127.0.0.1:5230/api/v1/folders"
curl "http://127.0.0.1:5230/api/v1/tags"
```

## MCP Integration (AI Assistants & Agents)

Mote exposes a standards-compliant **Model Context Protocol (2025-03-26 / 2025-06-18)** server with **10 tools** (`search_notes`, `list_notes`, `get_note`, `create_note`, `append_note`, `update_note_meta`, `delete_note`, `list_folders`, `create_folder`, `list_tags`) and **4 resource endpoints** (`mote://notes/recent`, `mote://folders`, `mote://tags`, `mote://notes/{id}`).

### Option 1: Streamable HTTP (`/mcp`)

Point MCP clients that support Streamable HTTP directly to `http://127.0.0.1:5230/mcp` (advertised as `mcp_endpoint` in `GET /api/v1/meta`):

```json
{
  "mcpServers": {
    "mote": {
      "url": "http://127.0.0.1:5230/mcp"
    }
  }
}
```

### Option 2: Stdio Bridge (`mote mcp`)

For stdio-based clients (Claude Desktop, Cursor, Antigravity, etc.), use `mote mcp`, which bridges newline-delimited JSON-RPC 2.0 over stdin/stdout to your running Mote server's `/mcp` endpoint (zero SQLite lock contention, works with local or remote instances):

```json
{
  "mcpServers": {
    "mote": {
      "command": "/path/to/mote",
      "args": ["mcp", "--server", "http://127.0.0.1:5230"]
    }
  }
}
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
