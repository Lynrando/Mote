# Mote

Mote is a calm, pure-Go local personal notes app combining a pure native **MyGo GPU desktop shell**, an embedded **local Go HTTP/REST/SSE/MCP server**, and a **full-featured CLI**, packaged into a single zero-CGO binary.

## Architecture Highlights

- **100% Pure-Go Native GPU Desktop (`github.com/egoist/mygo` + Quiet.md `internal/design` & `internal/quietui`)**:
  - Zero WebView, zero Node.js/JS runtime, zero CGO: compiles into a single self-contained native binary with a calm Quiet.md frameless GPU desktop shell (`1240×820`, macOS vibrant sidebar, Light/Dark adaptive OKLab palette, Feishu/Craft typography, standard/wide/full paper widths).
  - Pure-Go native **Tiptap ProseMirror JSON** block editor (`internal/quietui/editor`: multi-column layouts, callouts, toggle headings, code blocks with syntax highlighting, Notion-style grouped slash menu, `[[wikilinks]]`, floating TOC, in-page find/replace, CAS drag-and-drop attachments).
  - Pure-Go GPU **LaTeX Math & Mermaid Diagram** vector renderers (`internal/quietui/renderers`) and **Mote Canvas** infinite whiteboard (`internal/quietui/whiteboard`) with sidebar drag-and-drop note/folder attachment and live expanded note editing cards.
  - Native system tray / macOS menu bar icon («打开 Mote / Quick Note / 退出») with configurable close-to-hide (`hide_on_close`), plus customizable global **Quick Note** floating window (`640×800`, default **`⌥ Space` / `Alt+Space`**) that saves directly into SQLite and updates open windows live via `events.Broker`/SSE.
- **Local Storage, Embedded Server, CLI & MCP**:
  - Pure-Go SQLite WAL dual-pool (`modernc.org/sqlite`) stored at `~/.mote` (or `--data`): `mote.db`, `assets/` content-addressed attachments, `ui_prefs.json`, `desktop.json`, and `cache/thumbs/` bounded LRU thumbnail cache.
  - Native desktop connects directly to in-process `noteops`/`blob`/`events` services (zero HTTP latency) while simultaneously booting an embedded local Go HTTP/REST/SSE/MCP server (or subscribing to an existing server's SSE stream without port conflicts) so CLI & AI MCP clients synchronize live.
- **Loopback Security Guardrails**:
  - Listens on `127.0.0.1:5230` by default with loopback `Host` header DNS-rebinding protection, strict `Origin` allowlist (same-origin + local `localhost` / `127.0.0.1` dev origins), and `Content-Type: application/json` enforcement on `POST /mcp`.

## Quick Start

```bash
# Compile zero-CGO pure-Go native binary (no Node.js / frontend build step!)
CGO_ENABLED=0 go build -o ./bin/mote ./cmd/mote

# Launch pure-native Quiet.md GPU desktop app (default command; auto-starts local server)
./bin/mote
# or explicitly:
./bin/mote desktop --data ~/.mote --addr 127.0.0.1:5230

# Or run the headless local server (REST API, SSE & Streamable HTTP /mcp)
./bin/mote serve --data ~/.mote --addr 127.0.0.1:5230
```

## Standalone CLI & Bundled Agent Skill

Mote CLI can be installed **independently** without the desktop GUI (`-tags cli`, zero `mygo`/GPU dependencies) and ships with a built-in **Agent Skill** (`skills/mote/SKILL.md` + `references/commands.md`) embedded right inside the binary:

```bash
# 1. One-line install from GitHub Releases (installs `mote` + Agent Skill to ~/.agents/skills/mote)
curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_cli.sh | bash

# 2. Or build & install standalone CLI + Skill from a local checkout
./scripts/install_cli.sh --from-source
# (or: make install-cli)

# 3. Or install directly with Go (zero GUI dependencies)
go install -tags cli github.com/Lynrando/Mote/cmd/mote@latest
mote skill install --target agents   # supports: agents, claude, codex, cursor, agy, all
```

Manage the bundled Agent Skill anytime:

```bash
mote skill status                          # check installation & sync status across agent directories
mote skill install --target agents,claude  # install/sync to specific agent hosts (or --dir <path>)
mote skill show                            # print bundled SKILL.md
mote skill uninstall --target agents       # cleanly remove installed skill

# Self-upgrade standalone CLI (verifies SHA-256 & automatically syncs installed Agent Skills)
mote upgrade --check [--json]              # check for a newer GitHub Release
mote upgrade [--version vX.Y.Z]            # download, verify SHA-256, and atomically replace `mote`
```

## CLI Commands

All CLI commands share the single `mote` binary and **work even when the desktop app and `mote serve` are NOT running** (Auto-Direct Local Mode):

- **Default (zero config)**: probes a running local Mote server (`<data_dir>/server.json` or `http://127.0.0.1:5230`, timeout `<= 150ms`). If running, routes over HTTP so open desktop/browser windows refresh live via SSE; if closed, seamlessly opens `<data_dir>/mote.db` (SQLite WAL) + `<data_dir>/assets` directly in-process with zero open ports.
- **Force direct local mode**: pass `--direct` or `--data <dir>` (env `MOTE_DATA_DIR`, default `~/.mote`) without `--server`.
- **Explicit server mode**: pass `--server <url>` or set `MOTE_SERVER` to strictly target a local or remote HTTP server without falling back locally.

```bash
# Quick capture (positional args, inline #tags, [[wikilinks]], file, or stdin pipe)
mote add "Buy milk & coffee #todo" --pin
mote add "参考 [[Work/Backend/Sprint Plan#Goals]]"
mote add --title "Sprint Plan" --folder "Work/Backend" --tag go,mcp --file ./plan.md
echo "Captured from pipe #ideas" | mote add

# Replace note Markdown body and/or title (alias: mote edit; auto-updates [[wikilinks]] & snapshots)
mote update 0195a3bc --title "Updated Plan" "## Scope\n\nUpdated body #go"
mote edit 0195a3bc --file ./revised.md
cat ./revised.md | mote update 0195a3bc -
mote update 0195a3bc --clear-title

# Append Markdown/plain-text blocks to an existing note (accepts short UUID prefix)
mote append 0195a3bc "Follow-up item #done"
echo "- Extra checklist item" | mote append 0195a3bc

# List, inspect, view backlinks/outlinks, and search notes (works offline with --direct / --data too)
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
mote folder rename "Work/Backend" "Platform"
mote folder rm "Work/Platform"              # Non-cascading soft delete

# Templates (list built-in/custom templates & instantiate with {{date}}/{{time}}/{{datetime}}/{{weekday}})
mote template ls [--scope note|database|any] [--json]
mote add --template "会议纪要" --folder "Work/Meetings" --tag sync
mote add --template "技术方案" --db --title "缓存架构方案"

# Infinite Whiteboards (standalone & embedded canvases, plus attaching Mote notes as noteCards)
mote board ls [--json]
mote board new "System Architecture" --folder "Work/Backend" [--json]
mote board show 0195a3bc [--json]
mote board attach <board-id> <note-id> [--x 120] [--y 80] [--mode compact|expanded] [--json]
mote board detach <board-id> <note-id> [--json]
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
- `GET /api/v1/workspace` — fast workspace snapshot (folders, database, properties, views, note summaries, tags, templates, backlink_counts, whiteboard summaries with `attached_note_ids`)
- `GET / POST /api/v1/notes`, `GET / PATCH / DELETE /api/v1/notes/{id}`, `POST /api/v1/notes/{id}/append`, `POST /api/v1/notes/{id}/restore`, `GET /api/v1/notes/{id}/backlinks`, `GET /api/v1/notes/{id}/headings`, `GET /api/v1/notes/{id}/revisions`, `GET /api/v1/notes/{id}/revisions/{revId}`, `POST /api/v1/notes/{id}/revisions/{revId}/restore`, `GET /api/v1/notes/{id}/export/md`
- `GET / POST /api/v1/folders`, `PATCH / DELETE /api/v1/folders/{id}`, `POST /api/v1/folders/{id}/restore`
- `POST /api/v1/database/enable`, `PATCH / DELETE /api/v1/database`
- `POST /api/v1/properties`, `PATCH / DELETE /api/v1/properties/{id}`, `PUT / DELETE /api/v1/notes/{id}/properties/{propId}`
- `POST /api/v1/views`, `PATCH / DELETE /api/v1/views/{id}`
- `GET / POST /api/v1/templates`, `GET / PATCH / DELETE /api/v1/templates/{id}`, `POST /api/v1/templates/{id}/instantiate`
- `GET / POST /api/v1/whiteboards`, `GET / PATCH / DELETE /api/v1/whiteboards/{id}`, `POST /api/v1/whiteboards/{id}/restore`, `POST /api/v1/whiteboards/{id}/attach-note`, `DELETE /api/v1/whiteboards/{id}/attach-note/{noteId}`
- `GET /api/v1/search?q=&limit=`, `GET /api/v1/tags`, `GET /api/v1/export/zip`, `POST /api/v1/import/zip`, `POST /api/v1/import/markdown`
- `POST /api/v1/blobs` (multipart `file` or raw binary), `POST /api/v1/blobs/fetch-url` (localize external `http(s)` image to local CAS), `GET /api/v1/blobs/{sha256}` (`Range`, `immutable`, `?thumb=w400|w800`)
- `GET /api/v1/events` — Server-Sent Events (`event: change`, including `entity: "template"`, `entity: "whiteboard"`, and `entity: "desktop_settings"`)

## MCP Integration (AI Assistants & Agents)

Mote exposes a standards-compliant **Model Context Protocol (2025-03-26 / 2025-06-18)** server with **78 tools** covering notes, block-level editing, revision history, folders, tags, Collections (properties, views, records, and templates), standalone templates, infinite whiteboards & elements, inline/page comments, and demo seeding, plus **8 resource endpoints** (`mote://notes/recent`, `mote://notes/{id}`, `mote://folders`, `mote://tags`, `mote://collections`, `mote://collections/{id}`, `mote://whiteboards`, `mote://whiteboards/{id}`).

### Stdio Zero-App Auto Mode (`mote mcp` — Recommended)

No need to keep the Mote desktop app or `mote serve` running! `mote mcp` automatically routes through a running local server when open (live desktop UI sync via SSE) and seamlessly falls back to in-process SQLite WAL when the app is closed (even mid-session):

```json
{
  "mcpServers": {
    "mote": {
      "command": "/path/to/mote",
      "args": ["mcp"]
    }
  }
}
```

Pass `["mcp", "--direct", "--data", "/custom/path"]` to force pure direct local SQLite mode, or `["mcp", "--server", "http://127.0.0.1:5230"]` to strictly bridge to an explicit HTTP server.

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

## Configuration

Precedence: `CLI Flags > MOTE_* Environment Variables > Defaults`

- `MOTE_ADDR` / `--addr` (default `127.0.0.1:5230`)
- `MOTE_DATA_DIR` (or `MOTE_DATA`) / `--data` (default `~/.mote`)
- `MOTE_SERVER` / `--server` (explicit CLI/MCP HTTP server URL; disables local direct fallback unless `--direct` is set)
- `MOTE_CORS_ORIGINS` / `--cors-origins` (optional extra comma-separated allowed origins)
- `MOTE_MAX_BLOB_MB` / `--max-blob-mb` (default `50`)
- `MOTE_THUMB_CACHE_MB` / `--thumb-cache-mb` (default `256`)
- `MOTE_QUICKNOTE_HOTKEY` / `--quicknote-hotkey` (default `Alt+Space`; persisted settings live in `~/.mote/desktop.json`)
