<div align="center">

<img src="build/icons/mote-icon-256.png" alt="Mote App Icon" width="112" height="112" />

# Mote

**Open-source, local-first Markdown notes, live AI-authored HTML blocks, multi-view Collections, and an infinite vector Canvas — built on an ultra-lean Electron + Pure-Go Sidecar architecture (zero CGO, extreme size & memory diet), backed by SQLite WAL + FTS5, E2EE cloud sync, standalone Go CLI, and an 84-tool MCP server for AI agents.**

[![Release](https://img.shields.io/github/v/release/Lynrando/Mote?style=flat-square&color=007AFF)](https://github.com/Lynrando/Mote/releases)
[![Platforms](https://img.shields.io/badge/Platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-555555?style=flat-square)](#install)
[![Architecture](https://img.shields.io/badge/Stack-Electron%20%2B%20Pure%20Go%20Sidecar-00ADD8?style=flat-square)](go.mod)
[![License](https://img.shields.io/github/license/Lynrando/Mote?style=flat-square)](LICENSE)

[Why Mote](#why-mote) · [Highlights](#highlights) · [Shortcuts](#keyboard-shortcuts) · [Install](#install) · [CLI Guide](#mote-cli) · [AI & MCP](#ai-agents--mcp) · [Configuration](#configuration) · [Build](#build-from-source)

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mote-home-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/mote-home-light.png" />
  <img src="docs/assets/mote-home-light.png" alt="Mote Apple Liquid Glass Workspace with Frosted Folder Pockets, Note, Canvas, and Collection Previews" width="100%" />
</picture>

</div>

---

## Why Mote?

Mote brings together a battle-tested Chromium + Tiptap v3 block editor, first-class Live HTML Blocks, multi-view Collections, an infinite vector Canvas, and a zero-CGO pure-Go local engine for terminals and AI agents:

- **Ultra-Lean Electron + Pure-Go Sidecar** — Single-file bundled Electron main/preload (`0` runtime `node_modules`), lazy route/editor/KaTeX/Mermaid code splitting, stripped Chromium locales & SwiftShader, ULMO LZMA packaging, and a memory-tuned pure-Go sidecar (`GOMEMLIMIT=36MiB`, lean SQLite WAL + FTS5 caches, automatic stdin-EOF exit) with zero orphan processes.
- **Plaintext Local Vault + Zero-Knowledge Cloud Sync** — Your workspace lives locally in `~/.mote` for instant full-text search, CLI, and MCP access. Turn on optional **End-to-End Encrypted Sync** (`XChaCha20-Poly1305` + `64 MiB Argon2id` + `160-bit` recovery key) to sync notes, revision history, and workspace preferences seamlessly through iCloud Drive, Google Drive, Dropbox, OneDrive, or Syncthing — without exposing plaintext to the cloud.
- **Notes, Databases & Infinite Canvas in One Graph** — Connect rich block notes, structured Collections, and vector whiteboards through `[[wikilinks]]` with hover previews, `![[Note#Heading]]` block transclusion, unlinked-mention discovery, a native GPU Knowledge Graph, `mote://` deep links, chromatic `#tags`, reusable `@Today` / `@Weekday` templates, and lossless Markdown + HTML/PDF/`.zip` export.
- **Desktop + CLI + MCP Parity — Built for Human–Agent Co-Creation** — Every workflow works identically from the desktop app, the standalone `mote` CLI (even when the app is closed), and AI agents over the built-in **84-tool MCP server** (with built-in prompts and live resource subscriptions). With **interactive Live HTML Blocks (`window.mote`)** and **`mote watch`**, agents go far beyond static Markdown to build stateful dashboards, live Collection widgets, custom charts, and interactive tools right inside your notes.

---

## Highlights

### Apple Liquid Glass Workspace & Floating Sidebar

Designed around a single unified **Apple Liquid Glass** interface with a continuous OKLab prism-aurora backdrop, a streamlined single-row glass topbar, specular Fresnel rims, translucent frosted folder pockets with live nested previews, and calm tinted reading surfaces inside notes and Collections.

- **Default-Collapsed Floating Hover Sidebar (`⌘\` / `Ctrl+\`)**: Keeps the workspace focused on your content. Hover the top-left toggle to reveal a floating glass sidebar lens (kept open automatically while navigating its hover bridge, menus, inline rename, or drag-and-drop), or click / press `⌘\` (`Ctrl+\`) to pin it docked.
- **Zero-Friction Creation & Dynamic Title Bars**: A streamlined vertical `+` menu (`New Note`, `Folder`, `Canvas`, `Collection`), inline zero-persistence folder drafts, body-first cursor focus on new blank notes, and automatic silent cleanup of untouched empty items. Title bar insets adapt automatically across macOS (windowed & fullscreen), Windows, and Linux.
- **Appearance & Accessibility**: Configure **System / Light / Dark** themes, **Standard / Wide / Full** page widths, **Text size** (`Small` / `Default` / `Large`), and **Reduce transparency** (opaque high-contrast fallback that also respects OS accessibility and reduced-motion preferences) directly in **Settings → Appearance**.
- **Hidden Space (`⌘⇧H` / `Ctrl+Shift+H`)**: Keep private folders, notes, canvases, and Collections out of standard browse views and default `⌘K` search, with clear inherited indicators and one-click recovery.

---

### Fluid Block Editor, Math & Diagrams

Write cleanly with `/` slash commands (including full-width `／` triggers and Chinese pinyin aliases), multi-column drag-and-drop layouts (auto-stacking on narrow viewports), callouts, toggle headings, **sortable and alignable GFM tables**, code blocks with alias language filtering (`ts`, `js`, `yml`, `rs`, …) plus soft wrap and line-number toggles, **`[[wikilinks]]` with instant hover preview** and unlinked-mention linking, **`![[Note]]` / `![[Note#Heading]]` block transclusion** (`/embed`), rich **PDF & audio attachment cards** (page count/title extraction and 28-bar waveform + duration), and chromatic `#tags`. Both **LaTeX math** (inline & block, with inline syntax hints) and **8 Mermaid diagram families** (`flowchart`, `sequenceDiagram`, `stateDiagram-v2`, `classDiagram`, `erDiagram`, `mindmap`, `gantt`, `pie`) render natively on the GPU — no browser engine required — and export cleanly to standalone **HTML** or pure-Go **PDF**.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mote-editor-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/mote-editor-light.png" />
    <img src="docs/assets/mote-editor-light.png" alt="Mote Block Editor with Multi-Column Layout, Chromatic Tags, LaTeX Math, and Live Mermaid Diagram" width="100%" />
  </picture>
</p>

- **Side-by-Side Margin Comments & Hover Preview (`⌘⇧M`)**: On wide windows, active comments appear beside the document with zero prose reflow; on compact viewports, right-gutter badges keep text unobstructed and preview threads on hover.
- **Floating Glass Outline & Enhanced Find/Replace (`⌘F` / `⌘⌥F`)**: Hover or click-pin the circular left-edge `≡` outline trigger with live active-heading tracking across scrolls. Search in page with selection prefill, `⌘G` / `⌘⇧G` navigation, whole-word matching, regex `$1` capture-group replacement, and undoable **Replace all**.
- **Multi-Block Selection & Formatting Toolbar**: Clear inline formatting in one click from the selection toolbar, or select multiple blocks for batch formatting, indentation, duplication, and moving via the floating multi-block bar.
- **Version History with Diff & Manual Snapshots**: Browse automatic snapshots alongside manual **Save snapshot** checkpoints, inspect block/line-level **Diff** highlights directly inside the preview banner, and roll back any version with one-click Undo.

---

### Live HTML Blocks — Infinite Extensibility with AI Agents

Markdown is ideal for human narrative, while **HTML Blocks** unlock an open-ended visual canvas for AI agents inside any note. Instead of being boxed into a fixed set of block types, agents can compose **live KPI dashboards, custom SVG / Canvas / ECharts visualizations, comparison matrices, interactive calculators, release trackers, or domain-specific widgets** right alongside your prose — and update them in place via CLI or MCP with instant SSE refresh.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mote-html-block-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/mote-html-block-light.png" />
    <img src="docs/assets/mote-html-block-light.png" alt="Mote Live HTML Block with AI-Generated KPI Dashboard and Side-by-Side Block Comment" width="100%" />
  </picture>
</p>

- **Instant Snapshot Handoff, Zero Flash**: Persisted on-disk **2× Retina PNG snapshots** (bounded LRU cache of 128 snapshots / 64 MiB, 30-day TTL) pair with WebView prewarming, double-`rAF` swap, and scroll-anchor stabilization so reopening long or HTML-rich notes renders immediately with smooth, jump-free outer-document scrolling.
- **Pure Direct Preview, Zero Learning Curve**: HTML blocks render directly as native visual components with zero code-editor chrome or mode toggles (```` ```html ```` stays a regular syntax-highlighted code block). Automatic `--mote-*` CSS variables and `color-scheme: light dark` harmonize agent-generated visuals across Light & Dark themes with intrinsic auto-sizing.
- **`window.mote` Interactive Bridge**: Live HTML blocks can read and persist per-block JSON state (`getState()` / `setState(patch)`, serialized losslessly as `<!-- mote:html state=... -->`), query live workspace Collections (`queryCollection(ref, opts)` + `onDataChange(fn)`), and trigger native navigation (`navigate(target, {split})`, `<a href="mote://...">`, `<a data-wikilink="...">`) while remaining strictly sandboxed (`connect-src 'none'`).
- **Human–Agent Iteration Loop (`⌘⇧M` + `mote watch`)**: Drag HTML blocks into multi-column layouts or leave a **Block Comment (`⌘⇧M`)** directly on any rendered component (highlighted with a warm amber accent). Agents stream live workspace and comment events via **`mote watch`** (NDJSON) or MCP Resource Subscriptions and refine the visual block in place while surrounding prose stays untouched.
- **Lossless, Searchable & Sandboxed**: Persisted cleanly in Markdown as `<!-- mote:html --> ... <!-- /mote:html -->` (with optional `state=<base64url>`), with visible text extracted (stripping `<style>` / `<script>`) for `⌘K` search and `⌘F` in-page find. Plain notes create **0 WebViews and 0 MB of WebKit memory**; active HTML blocks run inside an ephemeral sandbox (`connect-src 'none'`, capped at **6 live WebViews per window** with idle reclamation).

---

### Multi-View Collections & Dynamic Templates

Organize roadmaps, reading lists, or personal trackers in local structured databases with **Table, Board, Gallery, List, and Calendar** views and 12 typed properties (`text`, `number`, `select`, `multi_select`, `status`, `date`, `checkbox`, `url`, `email`, `phone`, `created_time`, `updated_time`).

- **Fast Filtering, Sorting & Batch Actions**: Inline quick-search, property filters, clickable removable sort chips, pinned table headers, `Shift+Click` range selection across views, global `#tag` batch editing, and broad `ToastUndo` recovery.
- **Rich Board, Gallery & Calendar Controls**: Rename, recolor, collapse, reorder, or hide empty Board columns (with an ungrouped drop target while dragging), display responsive Gallery cover thumbnails, schedule records on a monthly **Calendar** grid, and edit details in place via the resizable **Side-Peek** drawer or embedded `/collection` blocks.
- **Dynamic Templates**: Build reusable Note and Collection templates with live-previewed `@Today`, `@Now`, `@Time`, and `@Weekday` title tokens.

<p align="center">
  <img src="docs/assets/mote-collections.png" alt="Mote Multi-View Collections with Inline Search and Removable Sort Chips" width="100%" />
</p>

---

### Infinite Vector Canvas

Sketch system architectures and map ideas with shapes, pressure-sensitive freehand ink, **straight, curved, and obstacle-aware orthogonal connectors**, sticky notes, and frames — click directly anywhere on a blank canvas to start typing, **branch mindmaps rapidly with `Tab` (child) and `Enter` (sibling)**, **group/ungroup (`⌘G` / `⌘⇧G`) and lock (`⌘⇧L`) elements**, run **auto-layout (`⌘⇧A`)**, step through numbered or spatial slides in **Frame Presentation Mode (`⌘⌥P`)**, convert bidirectionally **between Mermaid diagrams and editable Canvas scenes**, toggle grid snapping alongside smart alignment guides, embed `/canvas` blocks inside notes, or attach notes as live interactive NoteCards. Contrast-adapted text colors keep labels crisp across Light and Dark themes, strict scene parsing protects corrupted data from overwrite, and any board exports cleanly to **`.svg`**, **`.png`**, or **Mermaid (`.mmd`)**.

<p align="center">
  <img src="docs/assets/mote-canvas.png" alt="Mote Infinite Vector Canvas with Shapes, Curved Connectors, NoteCard, and Grid Snap" width="100%" />
</p>

---

### Built for Desktop Flow

- **Spotlight-Style Command Palette & Hybrid Search (`⌘K` / `Ctrl+K`)** — Frameless instant search across notes, Collection records, folders, tags, headings, and canvases powered by FTS5 trigram indexing plus local character 3-gram & word TF-IDF hybrid reranking, with a `>` prefix for commands-only filtering.
- **Side-by-Side Split View (`⌘⌥\` / `Ctrl+Alt+\` or `⌘+Click`)** — Open any two notes, Collections, or Canvases side by side with an adjustable divider and independent autosave.
- **Native GPU Knowledge Graph & `mote://` Deep Links** — Explore global or 1–2 hop local force-directed graphs across notes, Collection records, and whiteboards (colored by type, folder, or tag), and jump directly to any surface via `mote://` deep links (`mote://note/...`, `mote://collection/...`, `mote://board/...`, `mote://graph`, `mote://search?q=...`) or `mote open`.
- **Multi-Vault Switcher** — Switch seamlessly between separate local vaults (`--data` directories) with instant recent-vault filtering and native folder picking.
- **Transparent E2EE Cloud Folder Sync (3-Way Block Merge + GC)** — Pick any cloud-synced folder once in Onboarding or **Settings → Sync & Data**; Mote syncs notes, revisions, and workspace preferences automatically with `XChaCha20-Poly1305` + `Argon2id`, **automatic block-level 3-way ProseMirror merge** across concurrent multi-device edits (falling back to conflict copies only on same-block collisions), and one-command **`mote sync gc`** compaction.
- **Global Quick Note (`⌥ Space` / `Alt+Space`)** — Capture ideas from anywhere with honest draft save status, undoable **Discard**, chromatic `#tag` autocomplete, destination/template picking, and live sync to open windows.
- **Pin Notes to Desktop** — Pop out multiple notes simultaneously as always-on-top floating windows with live bidirectional sync.
- **Standalone `.md` File Editor** — Open external local Markdown files directly in Mote with **disk-change detection** (auto-reloads clean files, displays a non-blocking reload/keep banner when dirty, and prompts before overwriting concurrent external edits), **Reload from disk**, attachment picking, and one-click **Save to Mote**.
- **In-App Auto-Updates** — Check, SHA-256 verify, download with progress bar and cancel support, and restart directly from **Settings → Sync & Data** (or via the update-ready toast action).

<p align="center">
  <img src="docs/assets/mote-floating.png" alt="Mote Pinned Desktop Note and Global Quick Note" width="100%" />
</p>

---

## Keyboard Shortcuts

Shortcut hints throughout the app automatically adapt to your platform (`⌘`/`⌥` on macOS, `Ctrl`/`Alt` on Windows and Linux).

| macOS | Windows / Linux | Action |
|---|---|---|
| `⌘K` | `Ctrl+K` | Global Command Palette & instant search (prefix `>` for commands) |
| `⌥ Space` | `Alt+Space` | Open Global Quick Note (customizable or clearable in Settings) |
| `⌘\` | `Ctrl+\` | Pin or collapse the floating sidebar |
| `⌘⌥\` | `Ctrl+Alt+\` | Toggle Side-by-Side Split View (`⌘+Click` / `Ctrl+Click` opens links in split) |
| `⌘N` | `Ctrl+N` | New note in current folder context |
| `⌘F` / `⌘⌥F` | `Ctrl+F` / `Ctrl+Alt+F` | In-page Find / Find & Replace |
| `⌘G` / `⌘⇧G` | `Ctrl+G` / `Ctrl+Shift+G` | Jump to next / previous match (or Group / Ungroup on Canvas) |
| `⌘⇧M` | `Ctrl+Shift+M` | Add inline or block comment |
| `⌘⇧H` | `Ctrl+Shift+H` | Toggle Hidden Space |
| `⌘/` | `Ctrl+/` | Toggle full keyboard shortcuts reference |
| `⌘,` | `Ctrl+,` | Open Settings |
| `/` · `[[` · `![[` · `@` | `/` · `[[` · `![[` · `@` | Slash block menu (`／` also supported) · `[[wikilink]]` · `![[Note#Heading]]` transclusion · `@Today` / `@Now` |
| `⌘S` | `Ctrl+S` | Save immediately (main window, Quick Note, Pinned Note, external `.md`) |

---

## Install

### Desktop App

**macOS (recommended — one-line install, no Gatekeeper warning):**

```bash
curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_macos.sh | bash
```

Automatically detects Apple Silicon (`arm64`) or Intel (`amd64`), verifies `SHA256SUMS.txt`, and installs **Mote.app** to `/Applications` (pass `-s -- --open` to launch right after installing).

**Manual download (macOS `.dmg`, Linux, Windows):**

Download the latest release archive or disk image from [GitHub Releases](https://github.com/Lynrando/Mote/releases).

- **macOS `.dmg`**: Open `Mote-<version>-darwin-<arch>.dmg` and drag **Mote.app** to `/Applications`.
- **Auto-updates**: Once installed, Mote checks for new releases in the background and updates in place without re-triggering Gatekeeper (manageable in **Settings → Sync & Data**).

> [!NOTE]
> **If you downloaded the `.dmg` via a web browser on macOS**, macOS may show *"Apple could not verify Mote is free of malware"* because open-source builds are currently ad-hoc signed rather than Apple-notarized. Either use the one-line terminal installer above, or clear the browser quarantine attribute once after dragging `Mote.app` to `/Applications`:
> ```bash
> xattr -dr com.apple.quarantine /Applications/Mote.app
> ```
> (Alternatively, open **System Settings → Privacy & Security** and click **Open Anyway**.)

### Standalone CLI + Bundled Agent Skill

Need only the terminal and AI agent workflow? Install the **zero-GUI standalone CLI** (`-tags cli`, zero desktop dependencies). Every CLI install also includes Mote's bundled **Agent Skill** ([`skills/mote/SKILL.md`](skills/mote/SKILL.md)):

```bash
# 1. One-line install from GitHub Releases (verifies SHA-256 & installs Agent Skill)
curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_cli.sh | bash

# 2. Or install directly via Go (zero GUI dependencies)
go install -tags cli github.com/Lynrando/Mote/cmd/mote@latest
mote skill install --target agents

# 3. Keep CLI & installed Agent Skills up to date anytime
mote upgrade --check
mote upgrade
```

> [!TIP]
> Pass `--no-skill` to `install_cli.sh` to skip installing the Agent Skill, or `--skill-target agents,claude,codex,cursor,agy,all` to target specific AI coding assistants.

---

## Mote CLI

The `mote` CLI works seamlessly **whether or not the desktop app is running**:

- **Live Sync by Default**: Probes a running local Mote desktop app or `mote serve` (`<= 150ms`) so open windows refresh instantaneously via SSE.
- **Automatic Offline Direct Mode**: When no app/server is running (or when `--direct` / `--data <dir>` is passed), `mote` opens `<data_dir>/mote.db` (SQLite WAL) directly in-process with zero open ports.
- **Script & Agent Friendly**: Every subcommand supports `--json` for structured output and accepts short UUID prefixes, folder paths, or collection/board names.

### Notes & Search

```bash
# Quick capture from arguments, files, or stdin pipes (supports --tag and [[wikilinks]])
mote add "Ship v0.1.0 release notes" --tag release --pin
mote add --title "Sprint Plan" --folder "Work/Backend" --tag go,mcp --file ./plan.md
echo "Captured from terminal" | mote add --tag ideas

# List, hybrid-search, inspect backlinks / unlinked mentions, and open mote:// deep links
mote ls [--inbox | --folder "Work" | --tag go | --pinned | --trash] [--limit 20] --json
mote search "architecture" --hybrid --folder "Work" --json
mote show 0195a3bc --json
mote backlinks 0195a3bc --json
mote backlinks 0195a3bc --unlinked --json && mote link-mention <source-ref> 0195a3bc
mote open "mote://note/0195a3bc?split=1"

# Update, append, export HTML/PDF, organize, and soft-delete / restore
mote update 0195a3bc --title "Revised Plan" --file ./revised.md
mote append 0195a3bc "- Follow-up task #todo"
mote export-note 0195a3bc --out ./revised-plan.pdf
mote mv 0195a3bc --folder "Work/Archive"
mote tag 0195a3bc --add urgent --rm draft
mote rm 0195a3bc && mote restore 0195a3bc
```

### Block-Level Editing & Revision History

Mutate individual blocks inside rich documents without touching surrounding callouts, columns, tables, or inline comments:

```bash
mote block ls 0195a3bc --json
mote block append 0195a3bc "## Next Steps"
mote block insert 0195a3bc --target 2 --pos after "Review rollout checklist"
mote block convert 0195a3bc 3 callout --variant info --emoji "💡"
mote block move 0195a3bc 4 --target 1 --pos before

# Publish or iterate a live theme-aware HTML block directly from an agent or script
mote block append 0195a3bc --type html --file - --json <<'EOF'
<div style="display:grid;grid-template-columns:repeat(3,1fr);gap:12px">
  <div style="padding:12px;border:1px solid var(--mote-border);border-radius:10px;background:var(--mote-card)">
    <div style="font-size:12px;color:var(--mote-muted)">Active Teams</div>
    <div style="font-size:20px;font-weight:700">14,280</div>
  </div>
</div>
EOF
mote block update 0195a3bc <block-id> --html '<div>Updated live component</div>'

# Inspect and roll back revision snapshots
mote history ls 0195a3bc --json
mote history restore 0195a3bc <rev-prefix>
```

### Collections, Templates, Whiteboards & Comments

```bash
# Collections (alias: db) — schemas, views (table, board, gallery, list, calendar), rows, and templates
mote collection create "Roadmap" --folder "Work" --template tasks
mote collection prop add "Roadmap" "Priority" --type select --options P0:rose,P1:amber,P2:blue
mote collection view add "Roadmap" "Active" --type board --group-by Status --filter "Status:neq:Done"
mote collection view add "Roadmap" "Schedule" --type calendar
mote collection row add "Roadmap" --title "Standalone CLI" --set Status="In progress" --set Priority=P0
mote collection template new "Roadmap" --title "RFC: Auto-Update"

# Infinite Whiteboards (alias: canvas) — orthogonal routing & Mermaid <-> Canvas conversion
mote board new "System Architecture" --folder "Work"
mote board element add "System Architecture" --type rect --text "SQLite WAL" --x 360 --y 100
mote board element connect "System Architecture" <from-elem> <to-elem> --routing orthogonal --label "writes"
mote board from-mermaid "Service Flow" --code 'flowchart LR; API-->DB[(SQLite)]'
mote board to-mermaid "Service Flow" --out ./service-flow.mmd
mote board attach "System Architecture" 0195a3bc --x 120 --y 80 --mode compact
mote board svg "System Architecture" --out ./architecture.svg

# Inline/block/page comments & real-time NDJSON event streaming
mote comment add 0195a3bc "Double-check edge case" --quote "SQLite WAL"
mote comment ls 0195a3bc --json
mote watch --events comment,note --note 0195a3bc --max-events 1 --timeout 5m
```

### Encrypted Sync, Backup, Import, Skill & Self-Upgrade

```bash
# End-to-end encrypted cloud folder sync (Google Drive, iCloud, Dropbox, Syncthing, etc.)
mote sync set ~/Library/CloudStorage/GoogleDrive-you@gmail.com/My\ Drive/MoteSync --passphrase-stdin
mote sync status --json
mote sync now && mote sync gc --dry-run
mote sync lock && mote sync unlock --passphrase-stdin

# Lossless backup & Obsidian / Markdown import (preserves folders, local images & [[wikilinks]])
mote export --out ./mote-backup.zip [--include-trash]
mote import ./my-obsidian-vault --folder "Archive"
mote import ./mote-backup.zip

# Manage the bundled Agent Skill
mote skill status                          # check install & SHA-256 sync across agent hosts
mote skill install --target agents,claude  # targets: agents, claude, codex, cursor, agy, all
mote skill show                            # print bundled SKILL.md

# Self-upgrade Mote CLI (verifies SHA-256 & automatically syncs installed Agent Skills)
mote upgrade --check [--json]
mote upgrade [--version vX.Y.Z]
```

---

## AI Agents & MCP

Mote ships with a built-in **Model Context Protocol (`2025-03-26` / `2025-06-18`)** server exposing:
- **84 annotated tools** across notes & hybrid search (`mode: "hybrid"`), unlinked-mention discovery & linking, single-note HTML/PDF export (`export_note`), structured blocks (including interactive `window.mote` `htmlBlock`s), revision history, folders, tags, Collections & batch upsert, templates, whiteboards, orthogonal connectors & Mermaid ↔ Canvas conversion (`convert_mermaid_to_whiteboard`, `export_whiteboard_mermaid`), and comments.
- **4 built-in prompts** (`render-html-dashboard`, `address-note-comments`, `summarize-knowledge-topic`, `diagram-to-canvas-or-mermaid`).
- **8 resources with live subscriptions** (`mote://notes/recent`, `mote://notes/{id}`, `mote://folders`, `mote://tags`, `mote://collections`, `mote://collections/{id}`, `mote://whiteboards`, `mote://whiteboards/{id}` via `resources/subscribe` → `notifications/resources/updated`).

Together with **Block Comments** and **Live HTML Blocks**, Mote turns your local notes into a collaborative canvas where humans capture ideas, structure knowledge, and leave feedback, while AI agents synthesize data into custom interactive dashboards, diagrams, tables, and visual tools right inside the document.

### Stdio Mode (`mote mcp` — Recommended)

Works with or without the desktop app open (auto-bridges to a running local server for live UI sync, and falls back directly to SQLite WAL when closed):

```json
{
  "mcpServers": {
    "mote": {
      "command": "mote",
      "args": ["mcp"]
    }
  }
}
```

### Streamable HTTP (`/mcp`)

When the desktop app or `mote serve` is running (strictly bound to `127.0.0.1:5230` with Host & Origin loopback guardrails):

```json
{
  "mcpServers": {
    "mote": {
      "url": "http://127.0.0.1:5230/mcp"
    }
  }
}
```

For agent workflows using the shell directly, install the bundled skill via `mote skill install` (canonical source in [`skills/mote/SKILL.md`](skills/mote/SKILL.md)).

---

## Configuration

Precedence: `CLI Flags > MOTE_* Environment Variables > Defaults`

| Flag | Environment Variable | Default | Purpose |
|---|---|---|---|
| `--data` | `MOTE_DATA_DIR` / `MOTE_DATA` | `~/.mote` | Local vault directory (`mote.db`, `assets/`, `desktop.json`, `ui_prefs.json`) |
| `--addr` | `MOTE_ADDR` | `127.0.0.1:5230` | Local HTTP / REST / SSE / `/mcp` bind address |
| `--direct` | — | `false` | Force direct in-process SQLite WAL mode for CLI & MCP |
| `--server` | `MOTE_SERVER` | auto-detect | Explicit HTTP server URL for CLI & MCP |
| `--quicknote-hotkey` | `MOTE_QUICKNOTE_HOTKEY` | `Alt+Space` | Global Quick Note accelerator (editable or clearable in Settings) |
| — | `MOTE_SYNC_PASSPHRASE` | — | Non-interactive passphrase for `mote sync set` and `mote sync unlock` |
| — | `MOTE_NO_UPDATE_CHECK` | `false` | Set to `1` to disable automatic background update checks |

---

## Build from Source

Mote pairs a zero-CGO pure-Go sidecar/CLI (`cmd/mote`) with an ultra-lean Electron + React/Tiptap frontend (`desktop/`).

```bash
# Build Go sidecar + Electron frontend/main bundles
make build-desktop

# Launch desktop app locally
make dev-desktop

# Build or install the standalone zero-GUI Go CLI + bundled Agent Skill
make build-cli
make install-cli

# Run the headless local REST/SSE/MCP server only
make serve

# Package extreme-minimized macOS arm64 Mote.app and ULMO .dmg
make package-macos

# Run the full test suite (Go + TypeScript + Vitest)
make test

# Run real-world size, memory & rendering smoothness benchmark
make bench
```

## License

[MIT](LICENSE) © 2026 Lynran
