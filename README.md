# Mote

Mote is a calm, pure-Go local personal notes app combining a native **MyGo WebView desktop shell**, an embedded **local Go HTTP/REST/SSE/MCP server**, and a **full-featured CLI**, packaged into a single zero-CGO binary.

## Architecture Highlights

- **Clean Local Client–Server Separation**:
  - Frontend Web UI communicates solely over a clean REST API (`/api/v1/*`) + real-time SSE (`/api/v1/events`) against the local Go server — keeping the architecture cleanly decoupled for future remote hosting.
  - Pure-Go SQLite WAL dual-pool (`modernc.org/sqlite`) stored at `~/.mote` (or `--data`): `mote.db`, `assets/` content-addressed attachments, and `cache/thumbs/` bounded LRU thumbnail cache.
  - Native **Tiptap ProseMirror JSON** (`content_json`) stored directly in SQLite — zero CRDT/Yjs binary overhead.
- **Native MyGo Desktop Shell (`github.com/egoist/mygo`)**:
  - Zero-CGO native WebView window (`1240×820`, transparent/inset macOS title bar).
  - Auto-detects an already-running local Mote server on `--addr`, or automatically boots an embedded local Go HTTP server in-process (falling back to an ephemeral loopback port if `5230` is busy) and shuts it down cleanly on exit.
  - Native system tray / macOS menu bar icon («打开 Mote / Quick Note / 退出») with configurable close-to-hide (`hide_on_close`), plus customizable global **Quick Note** hotkey (default **`⌥ Space` / `Alt+Space`**, persisted in `~/.mote/desktop.json` or overridden via `MOTE_QUICKNOTE_HOTKEY` / `--quicknote-hotkey`) that saves straight into SQLite and updates open windows live via SSE.
- **Loopback Security Guardrails**:
  - Listens on `127.0.0.1:5230` by default with loopback `Host` header DNS-rebinding protection, strict `Origin` allowlist (same-origin + local `localhost` / `127.0.0.1` dev origins), and `Content-Type: application/json` enforcement on `POST /mcp`.

## Quick Start

```bash
# Build frontend (embedded into the Go binary) and compile zero-CGO binary
make build-web
make build

# Launch native desktop app (default command; auto-starts local server)
./bin/mote
# or explicitly:
./bin/mote desktop --data ~/.mote --addr 127.0.0.1:5230

# Or run the headless local server (great for Vite dev, browser, CLI & MCP)
./bin/mote serve --data ~/.mote --addr 127.0.0.1:5230
```

## CLI Commands

All CLI commands share the single `mote` binary and talk to `MOTE_SERVER` / `--server` (default `http://127.0.0.1:5230`, `--json` for machine-readable output). Every CLI write updates SQLite and broadcasts `/api/v1/events` so open desktop/browser windows refresh immediately.

```bash
# Quick capture (positional args, inline #tags, [[wikilinks]], file, or stdin pipe)
mote add "Buy milk & coffee #todo" --pin
mote add "参考 [[Work/Backend/Sprint Plan#Goals]]"
mote add --title "Sprint Plan" --folder "Work/Backend" --tag go,mcp --file ./plan.md
echo "Captured from pipe #ideas" | mote add

# Append Markdown/plain-text blocks to an existing note (accepts short UUID prefix)
mote append 0195a3bc "Follow-up item #done"
echo "- Extra checklist item" | mote append 0195a3bc

# List, inspect, view backlinks/outlinks, and search notes
mote ls [--inbox | --folder Work | --tag mcp | --pinned | --db | --trash] [--limit 20] [--json]
mote show 0195a3bc [--json]
mote backlinks 0195a3bc [--json]
mote search "sprint" --folder Work --tag go [--json]

# Organize notes & folders
mote mv 0195a3bc --folder "Work/Backend"    # or --inbox / --db
mote tag 0195a3bc --add urgent,v1 --rm todo
mote pin 0195a3bc && mote unpin 0195a3bc
mote rm 0195a3bc && mote restore 0195a3bc

mote folder ls [--json]
mote folder create "Backend" --parent "Work" --icon "💻"
mote folder rm "Work/Backend"               # Non-cascading soft delete

# Templates (list built-in/custom templates & instantiate with {{date}}/{{time}}/{{datetime}}/{{weekday}})
mote template ls [--scope note|database|any] [--json]
mote add --template "会议纪要" --folder "Work/Meetings" --tag sync
mote add --template "技术方案" --db --title "缓存架构方案"

# Infinite Whiteboards (standalone & embedded canvases)
mote board ls [--json]
mote board new "System Architecture" --folder "Work/Backend" [--json]
mote board show 0195a3bc [--json]
mote board rm 0195a3bc [--permanent]

# Export full workspace (Markdown + YAML Frontmatter + assets/ + _whiteboards/) to .zip
mote export --out ./mote-backup.zip

# Import Markdown files, Obsidian vaults, or exported .zip archives (auto-resolves folders, local images & [[wikilinks]])
mote import ./my-obsidian-vault --folder "Archive" [--json]
mote import ./notes-backup.zip [--json]
mote import ./meeting.md --folder "Work" [--json]
```

## REST API & SSE Overview

- `GET /healthz` / `GET /readyz` / `GET /api/v1/meta`
- `GET / PATCH /api/v1/desktop/settings` — persisted desktop & editor preferences (`quicknote_hotkey`, `hide_on_close`, `auto_localize_images`)
- `GET /api/v1/workspace` — fast workspace snapshot (folders, database, properties, views, note summaries, tags, templates, backlink_counts, whiteboard summaries)
- `GET / POST /api/v1/notes`, `GET / PATCH / DELETE /api/v1/notes/{id}`, `POST /api/v1/notes/{id}/append`, `POST /api/v1/notes/{id}/restore`, `GET /api/v1/notes/{id}/backlinks`, `GET /api/v1/notes/{id}/headings`, `GET /api/v1/notes/{id}/revisions`, `GET /api/v1/notes/{id}/revisions/{revId}`, `POST /api/v1/notes/{id}/revisions/{revId}/restore`, `GET /api/v1/notes/{id}/export/md`
- `GET / POST /api/v1/folders`, `PATCH / DELETE /api/v1/folders/{id}`, `POST /api/v1/folders/{id}/restore`
- `POST /api/v1/database/enable`, `PATCH / DELETE /api/v1/database`
- `POST /api/v1/properties`, `PATCH / DELETE /api/v1/properties/{id}`, `PUT / DELETE /api/v1/notes/{id}/properties/{propId}`
- `POST /api/v1/views`, `PATCH / DELETE /api/v1/views/{id}`
- `GET / POST /api/v1/templates`, `GET / PATCH / DELETE /api/v1/templates/{id}`, `POST /api/v1/templates/{id}/instantiate`
- `GET / POST /api/v1/whiteboards`, `GET / PATCH / DELETE /api/v1/whiteboards/{id}`, `POST /api/v1/whiteboards/{id}/restore`
- `GET /api/v1/search?q=&limit=`, `GET /api/v1/tags`, `GET /api/v1/export/zip`, `POST /api/v1/import/zip`, `POST /api/v1/import/markdown`
- `POST /api/v1/blobs` (multipart `file` or raw binary), `POST /api/v1/blobs/fetch-url` (localize external `http(s)` image to local CAS), `GET /api/v1/blobs/{sha256}` (`Range`, `immutable`, `?thumb=w400|w800`)
- `GET /api/v1/events` — Server-Sent Events (`event: change`, including `entity: "template"`, `entity: "whiteboard"`, and `entity: "desktop_settings"`)

## MCP Integration (AI Assistants & Agents)

Mote exposes a standards-compliant **Model Context Protocol (2025-03-26 / 2025-06-18)** server with **15 tools** (`search_notes`, `list_notes`, `get_note`, `get_backlinks`, `create_note`, `append_note`, `update_note_meta`, `delete_note`, `list_folders`, `create_folder`, `list_tags`, `list_templates`, `create_note_from_template`, `list_whiteboards`, `create_whiteboard`) and **4 resource endpoints** (`mote://notes/recent`, `mote://folders`, `mote://tags`, `mote://notes/{id}`).

### Streamable HTTP (`/mcp`)

```json
{
  "mcpServers": {
    "mote": {
      "url": "http://127.0.0.1:5230/mcp"
    }
  }
}
```

### Stdio Bridge (`mote mcp`)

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

## Configuration

Precedence: `CLI Flags > MOTE_* Environment Variables > Defaults`

- `MOTE_ADDR` / `--addr` (default `127.0.0.1:5230`)
- `MOTE_DATA` / `--data` (default `~/.mote`)
- `MOTE_CORS_ORIGINS` / `--cors-origins` (optional extra comma-separated allowed origins)
- `MOTE_MAX_BLOB_MB` / `--max-blob-mb` (default `50`)
- `MOTE_THUMB_CACHE_MB` / `--thumb-cache-mb` (default `256`)
- `MOTE_QUICKNOTE_HOTKEY` / `--quicknote-hotkey` (default `Alt+Space`; persisted settings live in `~/.mote/desktop.json`)
