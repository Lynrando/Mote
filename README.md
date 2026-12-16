<div align="center">

<img src="build/icons/mote-icon-256.png" alt="Mote App Icon" width="112" height="112" />

# Mote

**Open-source, local-first personal knowledge base and shared AI agent context hub — combining Markdown notes, a decaying Memos-style Inbox, a managed Agent Skills Hub, a unified cross-agent Memory Collection, Workspace Lint, Live HTML Blocks, multi-view Collections, and an infinite vector Canvas. Built on an ultra-lean Electron + Pure-Go Sidecar architecture (zero CGO, `0` runtime `node_modules`), backed by SQLite WAL + FTS5, E2EE cloud sync, standalone Go CLI, and a 130-tool MCP server.**

[![Release](https://img.shields.io/github/v/release/Lynrando/Mote?style=flat-square&color=007AFF)](https://github.com/Lynrando/Mote/releases)
[![Platforms](https://img.shields.io/badge/Platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-555555?style=flat-square)](#install)
[![Architecture](https://img.shields.io/badge/Stack-Electron%20%2B%20Pure%20Go%20Sidecar-00ADD8?style=flat-square)](go.mod)
[![MCP](https://img.shields.io/badge/MCP-130%20Tools%20%C2%B7%207%20Prompts%20%C2%B7%2013%20Resources-007AFF?style=flat-square)](#ai-agents--mcp)
[![License](https://img.shields.io/github/license/Lynrando/Mote?style=flat-square)](LICENSE)

[Why Mote](#why-mote) · [Agent-Native Workspace](#agent-native-workspace) · [Highlights](#highlights) · [Shortcuts](#keyboard-shortcuts) · [Install](#install) · [CLI Guide](#mote-cli) · [AI & MCP](#ai-agents--mcp) · [Configuration](#configuration) · [Build](#build-from-source)

<br />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mote-home-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/mote-home-light.png" />
  <img src="docs/assets/mote-home-light.png" alt="Mote Apple Liquid Glass Workspace with Frosted Folder Pockets, Note, Canvas, and Collection Previews" width="100%" />
</picture>

</div>

---

## Why Mote?

Mote is designed as a **fast, local-first knowledge kernel for both humans and AI agents** — stripping away the cognitive burden of organizing notes while giving every coding assistant a single, encrypted, queryable memory and workflow store:

- **Ultra-Lean Electron + Pure-Go Sidecar** — Single-file bundled Electron main (`~35 KB`) & preload (`~3 KB`) with **`0` runtime `node_modules`**, V8 bytecode caching, lazy route/editor/KaTeX/Mermaid code splitting, stripped Chromium locales, ULMO LZMA packaging, and a memory-tuned zero-CGO pure-Go sidecar (`GOMEMLIMIT=36MiB`, per-launch `X-Mote-Token` loopback auth, crash watchdog, automatic stdin-EOF exit).
- **Zero-Friction Capture + Agent-Driven Maintenance** — Drop fleeting thoughts, screenshots, and quick todos straight into a decaying **Inbox** without deciding folders or titles. Let built-in Agent Skills (**`mote-inbox-organizer`**, **`mote-workspace-lint`**, **`mote-agent-memory`**) triage memos, repair broken links, and distill long-term context via CLI or MCP.
- **One Memory & Skills Truth Source Across All Agents** — Stop duplicating preferences and skills across `.claude`, `.codex`, `.cursor`, `.gemini/antigravity`, `.config/opencode`, and `.codeium/windsurf`. Maintain Skills and Memory once in Mote: Skills auto-detect installed local apps and sync safely per machine, while external agents query and write directly to Mote's unified Memory Collection with multilingual hybrid recall and automatic deduplication.
- **Plaintext Local Vault + Zero-Knowledge E2EE Cloud Sync** — Your workspace lives locally in `~/.mote` (SQLite WAL + FTS5) for instant offline search, CLI, and MCP access. Turn on optional **End-to-End Encrypted Sync** (`XChaCha20-Poly1305` + `64 MiB Argon2id` + `160-bit` recovery key) to sync notes, Inbox, Skills, Memory, revision history, and workspace preferences across computers via iCloud Drive, Google Drive, Dropbox, OneDrive, or Syncthing — while keeping machine-specific app paths strictly local.
- **100% Desktop + CLI + MCP Parity** — Every workspace capability works identically from the desktop UI, the standalone `mote` CLI (even when the desktop app is closed), and AI agents over the built-in **130-tool MCP server** (with **7 prompts** and **13 live-subscribable resources**).

---

## Agent-Native Workspace

### Memos-Style Decaying Inbox

Reduce capture friction to zero while preventing your workspace from turning into a hoarding attic:

- **Instant Stream & Quick Note Default**: Capture directly in the inline frosted composer or from anywhere via **Global Quick Note (`⌥ Space` / `Alt+Space`)**, which routes to `Inbox` by default unless you pick a destination folder or Collection. Supports clipboard image paste (`⌘V`), image upload (`mote-blob://`), chromatic `#tags`, and inline interactive `- [ ]` task checkboxes right inside stream cards.
- **Intentional Two-Stage Expiration Policy**: Unfiled memos transition automatically from **Active → Stale → Trash** on your configurable schedule (visual 3-step **Policy** popover or `mote inbox policy set`). Important notes naturally nudge you (or an agent) to file them; truly disposable thoughts clean themselves up safely through Trash.
- **Safe Exemptions & Multi-Device Sync Guard**: Starred/pinned memos stay exempt, editing resets the timer (configurable), and moving a memo to any permanent folder or Collection graduates it permanently. During concurrent offline E2EE sync, explicit user graduation out of Inbox always beats another device's background expiration sweep.

### Managed Agent Skills Hub (`Skills/`)

Maintain reusable agent skills as regular Markdown documents inside your vault and distribute them safely to every AI tool installed on your computer:

- **4 Canonical Built-In Skills Included**:
  - [`mote`](skills/mote/SKILL.md) — Core Mote CLI, MCP, Live HTML Blocks, Collections, and Canvas guide
  - [`mote-inbox-organizer`](skills/mote-inbox-organizer/SKILL.md) — Triage and graduate Inbox memos into structured Notes, Collections, or Agent Memory
  - [`mote-workspace-lint`](skills/mote-workspace-lint/SKILL.md) — Audit and repair broken `[[wikilinks]]`, unlinked mentions, orphan notes, and hygiene drift
  - [`mote-agent-memory`](skills/mote-agent-memory/SKILL.md) — Cross-agent recall, deduplication, verification, and superseding against Mote's unified Memory Collection
- **Edit in Place & One-Click Sync**: Create single-file (`SKILL.md`) or multi-file skill bundles, import existing skill folders from disk, reset built-ins with revision backup, or hit **Sync** right from the note editor topbar while editing any file under `Skills/`.
- **Safe Manifest-Guarded Multi-App Sync**: Syncs to `~/.agents/skills`, `~/.claude/skills`, `~/.codex/skills`, `~/.cursor/skills`, `~/.gemini/antigravity/skills`, `~/.config/opencode/skills`, `~/.codeium/windsurf/skills`, or custom directories. Every Mote-managed skill carries a `.mote-skill.json` ownership manifest so unmanaged third-party skills are never overwritten or pruned unless `--force` is passed.
- **Machine-Local Target Config & Auto-Sync**: Skill Markdown content syncs across computers via E2EE `SyncFolder`, while per-computer target selections, custom local directories, and **Auto-sync on edit & cloud pull** live strictly in `<data_dir>/skills_sync_local.json`. Each machine automatically detects which AI apps are installed locally (`Installed` badge) so laptops never overwrite each other's local setup.

### Unified Cross-Agent Memory (`Memory`)

One local-first Collection acting as the **single source of truth** for long-term user preferences, engineering decisions, project invariants, and guardrails across all AI agents:

- **Lean Upfront UX**: Default table view and Side-Peek surface only the 4 high-signal fields (**Kind**, **Source Agent**, **Status**, **Pinned**) plus **Project** when set, keeping secondary agent metadata (**Scope**, **Confidence**, **Last Verified**, **External Ref**) neatly collapsed until needed. A subtle amber sidebar indicator highlights when `needs_review` entries await confirmation.
- **Multilingual Hybrid Recall (`recall_memories` / `mote memory recall`)**: Combines English word tokens + overlapping CJK 2-gram/3-gram tokenization, SQLite FTS5 BM25, and 256-dimensional pure-Go TF-IDF cosine similarity with project, pinned, confidence, and recency weighting — retrieving accurate memories even for unspaced Chinese or mixed bilingual natural-language queries.
- **Cross-Agent Smart Deduplication (`remember` / `mote memory add`)**: Automatically detects and refreshes matching active memories written by different agents across three tiers (exact `ExternalRef`, normalized title ignoring casing/whitespace/punctuation, and digit-guarded high-similarity titles within the same project & kind — never falsely merging versioned entries like `Go 1.23` vs `Go 1.24`), preserving `[[wikilinks]]`, merging tags, and refreshing `last_verified` (pass `--force-new` / `force_new: true` to bypass).
- **Optional Migration & Fenced Sync (`Sync Agents`)**: Pull legacy memories from `~/.claude/CLAUDE.md`, `~/.codex/AGENTS.md`, `.cursor/rules/*.mdc`, and `~/.gemini/antigravity/knowledge` into Mote idempotently, or export pinned core memories into fenced `<!-- mote:memory:start/end -->` blocks with a dry-run **Preview** before writing.

### Deterministic Workspace Lint (`⌘K → Lint Workspace` / `mote lint`)

Fast in-process knowledge base diagnostics across `links`, `structure`, `hygiene`, `inbox`, and `memory` — flagging broken `[[wikilinks]]`, unlinked mentions, orphan notes, untitled/empty drafts, duplicate titles, tag case drift, expiring Inbox memos, and unverified memories — paired with one-click safe deterministic auto-fix and dry-run preview.

---

## Highlights

### macOS 26 Tahoe Liquid Glass Workspace & Floating Sidebar

Designed around a unified **Apple macOS 26 Tahoe Liquid Glass** aesthetic with a continuous prism-aurora backdrop, a single-row contextual glass topbar, specular Fresnel rims, unified circular Tahoe checkboxes and pill switches, frosted folder pockets with live nested previews, and calm tinted reading surfaces.

- **Default-Collapsed Floating Hover Sidebar (`⌘\` / `Ctrl+\`)**: Keeps the workspace focused on content. Hover the top-left toggle to reveal a floating glass sidebar lens, or click / press `⌘\` (`Ctrl+\`) to pin it docked. Full-width nav rows with unified right-aligned counts cover `Inbox`, `Tags`, `Graph`, `Favorites`, `Skills`, `Memory`, and your workspace tree.
- **Zero-Friction Creation & Dynamic Title Bars**: Streamlined vertical `+` menu (`New Note`, `Folder`, `Canvas`, `Collection`), inline folder drafts, body-first cursor focus on new blank notes, and automatic silent cleanup of untouched empty items. Title bar insets adapt cleanly across macOS (windowed & fullscreen), Windows, and Linux.
- **Appearance & Accessibility**: Configure **System / Light / Dark** themes, **Standard / Wide / Full** page widths, **Text size** (`Small` / `Default` / `Large`), and **Reduce transparency** (opaque high-contrast fallback honoring OS reduced-motion preferences) directly in **Settings → Appearance**.
- **Hidden Space (`⌘⇧H` / `Ctrl+Shift+H`)**: Isolate private folders, notes, canvases, and Collections from browse views and default `⌘K` search, with clear inherited indicators and one-click unhide.

---

### Fluid Block Editor, Math & Diagrams

Powered by **Tiptap v3** with `/` slash commands (including full-width `／` triggers and Chinese pinyin aliases), multi-column drag-and-drop layouts (`@dnd-kit`), callouts, toggle headings, **sortable and alignable GFM tables**, code blocks with syntax highlighting (`lowlight`), alias language filtering (`ts`, `js`, `yml`, `rs`, …), soft wrap and line-number toggles, **`[[wikilinks]]` with instant hover preview** and unlinked-mention linking, **`![[Note]]` / `![[Note#Heading]]` block transclusion** (`/embed`), rich **PDF & audio attachment cards**, and chromatic `#tags`. **LaTeX math** (`KaTeX`) and **Mermaid v11 diagrams** (`flowchart`, `sequenceDiagram`, `stateDiagram-v2`, `classDiagram`, `erDiagram`, `mindmap`, `gantt`, `pie`, and more) lazy-load on demand with zero cost on plain notes and export cleanly to standalone **HTML** or pure-Go **PDF**.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mote-editor-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/mote-editor-light.png" />
    <img src="docs/assets/mote-editor-light.png" alt="Mote Block Editor with Multi-Column Layout, Chromatic Tags, LaTeX Math, and Live Mermaid Diagram" width="100%" />
  </picture>
</p>

- **Margin Comments Drawer & Selection Anchors (`⌘⇧M`)**: Attach inline quote comments, block comments, or page threads with resolve/reopen, reply editing, and jump-to-highlight navigation.
- **Floating Outline & Enhanced Find/Replace (`⌘F` / `⌘⌥F`)**: Hover or pin the left-edge `≡` outline trigger with live active-heading tracking. Search in page with selection prefill, `⌘G` / `⌘⇧G` navigation, case/whole-word/regex matching, `$1` capture-group replacement, and undoable **Replace all**.
- **Version History with Diff & Manual Snapshots**: Browse automatic snapshots alongside manual **Save snapshot** checkpoints, inspect **Diff** highlights inside the preview banner, and roll back any version with one-click Undo.

---

### Live HTML Blocks — Infinite Extensibility with AI Agents

Markdown is ideal for human narrative, while **HTML Blocks** unlock an open-ended visual canvas for AI agents inside any note. Agents can compose **live KPI dashboards, custom SVG / Canvas / ECharts visualizations, comparison matrices, interactive calculators, release trackers, or domain-specific widgets** alongside your prose — and update them in place via CLI or MCP with instant SSE refresh.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mote-html-block-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/mote-html-block-light.png" />
    <img src="docs/assets/mote-html-block-light.png" alt="Mote Live HTML Block with AI-Generated KPI Dashboard and Side-by-Side Block Comment" width="100%" />
  </picture>
</p>

- **Direct Theme-Aware Preview**: HTML blocks render directly as native visual components with zero code-editor chrome (```` ```html ```` stays a syntax-highlighted code block). Automatic `--mote-*` CSS variables and `color-scheme: light dark` harmonize agent-generated visuals across Light & Dark themes with intrinsic auto-sizing and lightbox zoom.
- **`window.mote` Interactive Bridge**: Live HTML blocks can read and persist per-block JSON state (`getState()` / `setState(patch)`, serialized losslessly as `<!-- mote:html state=... -->`), query live workspace Collections (`queryCollection(ref, opts)` + `onDataChange(fn)`), and trigger native navigation (`navigate(target, {split})`, `<a href="mote://...">`, `<a data-wikilink="...">`) inside a strict sandbox (`connect-src 'none'`).
- **Human–Agent Iteration Loop (`⌘⇧M` + `mote watch`)**: Leave a **Block Comment (`⌘⇧M`)** on any rendered component; agents stream live workspace and comment events via **`mote watch`** (NDJSON) or MCP Resource Subscriptions and refine the visual block in place while surrounding prose stays untouched.
- **Lossless & Searchable**: Persisted cleanly in Markdown as `<!-- mote:html --> ... <!-- /mote:html -->` with visible text extracted (stripping `<style>` / `<script>`) for `⌘K` search and `⌘F` in-page find, and zero overhead on plain Markdown notes.

---

### Multi-View Collections & Dynamic Templates

Organize roadmaps, reading lists, Agent Memory, or personal trackers in local structured databases with **Table, Board, Gallery, List, and Calendar** views and 12 typed properties (`text`, `number`, `select`, `multi_select`, `status`, `date`, `checkbox`, `url`, `email`, `phone`, `created_time`, `updated_time`).

- **Virtualized Performance, Filtering, Sorting & Batch Actions**: Virtualized table rows (`@tanstack/react-virtual`), inline quick-search, property filters, removable sort chips, pinned table headers, `Shift+Click` range selection, global `#tag` batch editing, and broad `ToastUndo` recovery.
- **Unified Side-Peek & Rich View Controls**: Edit record prose and properties side by side in the unified frosted **Side-Peek** drawer (switchable between **Right panel** and **Top inline** layouts), drag cards across Board columns, display responsive Gallery covers, schedule dates with interactive calendar pickers (`react-day-picker`), or embed live `/collection` blocks inside notes.
- **Dynamic Templates**: Build reusable Note and Collection templates with live-previewed `@Today`, `@Now`, `@Time`, and `@Weekday` title tokens.

<p align="center">
  <img src="docs/assets/mote-collections.png" alt="Mote Multi-View Collections with Inline Search and Removable Sort Chips" width="100%" />
</p>

---

### Infinite Vector Canvas

Sketch system architectures and map ideas with shapes, pressure-sensitive freehand ink (`perfect-freehand`), **straight, curved, and obstacle-aware orthogonal connectors**, sticky notes, and frames — click directly anywhere on a blank canvas to start typing, **branch mindmaps rapidly with `Tab` (child) and `Enter` (sibling)**, **group/ungroup (`⌘G` / `⌘⇧G`) and lock (`⌘⇧L`) elements**, run **auto-layout (`⌘⇧A`)**, step through numbered or spatial slides in **Frame Presentation Mode (`⌘⌥P`)**, convert bidirectionally **between Mermaid diagrams and editable Canvas scenes**, toggle grid snapping alongside smart alignment guides, embed `/canvas` blocks inside notes, or attach notes as live interactive NoteCards. Any board exports cleanly to **`.svg`**, **`.png`**, or **Mermaid (`.mmd`)**.

<p align="center">
  <img src="docs/assets/mote-canvas.png" alt="Mote Infinite Vector Canvas with Shapes, Curved Connectors, NoteCard, and Grid Snap" width="100%" />
</p>

---

### Built for Desktop Flow

- **Spotlight-Style Command Palette & Hybrid Search (`⌘K` / `Ctrl+K`)** — Powered by `cmdk` + FTS5 trigram indexing + pure-Go character 3-gram & word TF-IDF hybrid reranking across notes, Collection records, folders, tags, headings, and canvases (prefix `>` for commands like `Lint Workspace`, `New Note`, `Settings`).
- **Side-by-Side Split View (`⌘⌥\` / `Ctrl+Alt+\` or `⌘+Click`)** — Open any two notes, Collections, or Canvases side by side with an adjustable divider and independent autosave.
- **Interactive Knowledge Graph (`d3-force`) & `mote://` Deep Links** — Explore global or 1–2 hop local force-directed graphs across notes, Collection records, and whiteboards (colored by type, folder, or tag), and jump directly to any surface via `mote://` deep links (`mote://note/...`, `mote://collection/...`, `mote://board/...`, `mote://inbox`, `mote://skills`, `mote://memory`, `mote://graph`, `mote://search?q=...`) or `mote open`.
- **Multi-Vault Switcher** — Switch seamlessly between separate local vaults (`--data` directories) with instant recent-vault filtering and native folder picking.
- **Transparent E2EE Cloud Folder Sync (3-Way Block Merge + GC)** — Pick any cloud-synced folder once in Onboarding or **Settings → Sync & Data**; Mote syncs notes, Inbox, Skills, Memory, revisions, and workspace preferences automatically with `XChaCha20-Poly1305` + `Argon2id`, **automatic block-level 3-way ProseMirror merge**, Inbox graduation protection, automatic post-pull Skill sync (when enabled), and **`mote sync gc`** compaction.
- **Global Quick Note (`⌥ Space` / `Alt+Space`)** — Floating capture window defaulting to **Inbox**, with destination/template switching, chromatic `#tag` autocomplete, honest save state, undoable **Discard**, and live SSE sync to open windows.
- **Pin Notes to Desktop & Standalone `.md` File Editor** — Pop out multiple notes as always-on-top floating windows, or open external local `.md` files with YAML frontmatter support, disk-change detection, **Reload from disk**, and one-click **Save to Mote**.
- **In-App Auto-Updates** — Check, SHA-256 verify, download with progress bar and cancel support, and restart directly from **Settings → Sync & Data**.

<p align="center">
  <img src="docs/assets/mote-floating.png" alt="Mote Pinned Desktop Note and Global Quick Note" width="100%" />
</p>

---

## Keyboard Shortcuts

Shortcut hints throughout the app automatically adapt to your platform (`⌘`/`⌥` on macOS, `Ctrl`/`Alt` on Windows and Linux).

| macOS | Windows / Linux | Action |
|---|---|---|
| `⌘K` | `Ctrl+K` | Global Command Palette & instant search (prefix `>` for commands, e.g. `Lint Workspace`) |
| `⌥ Space` | `Alt+Space` | Open Global Quick Note (defaults to Inbox; customizable in Settings) |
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

### Standalone CLI + Bundled Agent Skills

Need only the terminal and AI agent workflow? Install the **zero-GUI standalone CLI** (`-tags cli`, zero desktop dependencies). Every CLI install ships with Mote's 4 canonical **Agent Skills** ([`skills/`](skills/)):

```bash
# 1. One-line install from GitHub Releases (verifies SHA-256 & installs Agent Skill)
curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_cli.sh | bash

# 2. Or install directly via Go (zero GUI dependencies)
go install -tags cli github.com/Lynrando/Mote/cmd/mote@latest
mote skill sync --target agents

# 3. Keep CLI & installed Agent Skills up to date anytime
mote upgrade --check
mote upgrade
```

> [!TIP]
> Pass `--no-skill` to `install_cli.sh` to skip installing the Agent Skill, or `--skill-target agents,claude,codex,cursor,agy,opencode,windsurf,all` to target specific AI coding assistants.

---

## Mote CLI

The `mote` CLI works seamlessly **whether or not the desktop app is running**:

- **Live Sync by Default**: Probes a running local Mote desktop app or `mote serve` (`<= 150ms`) so open windows refresh instantaneously via SSE.
- **Automatic Offline Direct Mode**: When no app/server is running (or when `--direct` / `--data <dir>` is passed), `mote` opens `<data_dir>/mote.db` (SQLite WAL) directly in-process with zero open ports.
- **Script & Agent Friendly**: Every subcommand supports `--json` for structured output and accepts short UUID prefixes, folder paths, skill slugs, or collection/board names.

### Inbox, Skills Hub, Unified Memory & Workspace Lint

```bash
# Memos-style Inbox lifecycle & triage
mote inbox add "Benchmark cold boot after V8 codeCache" --tag perf,electron
mote inbox ls --state all --json
mote inbox move 0195a3bc --folder "Engineering"
mote inbox promote 0195a3bc --kind decision --project Mote
mote inbox snooze 0195a3bc --days 7
mote inbox sweep --dry-run
mote inbox policy set --stale-days 7 --delete-days 30 --exempt-favorites

# Managed Vault Skills (create, toggle, import, reset & manifest-safe multi-app sync)
mote skill ls --json
mote skill show mote-agent-memory
mote skill create release-preflight --desc "Pre-release test & signing checklist" --file ./SKILL.md
mote skill import ~/.cursor/skills/my-existing-skill
mote skill disable release-preflight && mote skill enable release-preflight
mote skill sync --target agents,claude,codex,cursor,agy,opencode,windsurf --prune --dry-run
mote skill sync --prune
mote skill reset mote-workspace-lint

# Unified Cross-Agent Memory (multilingual hybrid recall + cross-agent upsert dedup)
mote memory recall "前端图标规范与暗色模式" --project Mote --limit 10 --json
mote memory add "Never use sparkles icon anywhere in Mote" --kind rule --project Mote --agent claude --pin
mote memory ls --status needs_review --json
mote memory verify 0195a3bc
mote memory supersede 0195a3bc --title "Use SQLite WAL + FTS5" --content "Replaced DuckDB draft."
mote memory import --from all --dry-run --json
mote memory export --target claude,codex,cursor,agy --pinned --dry-run

# Deterministic Workspace Lint, Knowledge Graph, Status & Trash
mote lint --scope all --json
mote lint --fix --dry-run && mote lint --fix
mote graph --focus 0195a3bc --hops 2 --json
mote status --json
mote trash ls --json && mote trash empty
```

### Notes & Search

```bash
# Quick capture from arguments, files, or stdin pipes (supports --tag and [[wikilinks]])
mote add "Ship release notes" --tag release --pin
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

### Encrypted Sync, Backup, Import & Self-Upgrade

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

# Self-upgrade Mote CLI (verifies SHA-256 & automatically syncs installed Agent Skills)
mote upgrade --check [--json]
mote upgrade [--version vX.Y.Z]
```

---

## AI Agents & MCP

Mote ships with a built-in **Model Context Protocol (`2025-03-26` / `2025-06-18`)** server giving AI coding assistants complete control over the workspace:

- **130 annotated tools** covering notes & hybrid search (`mode: "hybrid"`), unlinked mentions, single-note HTML/PDF export, structured blocks & Live HTML Blocks, revision history, folders, global tag management, Trash & workspace status, Knowledge Graph queries, Collections & templates, infinite whiteboards & Mermaid ↔ Canvas conversion, comments, **Inbox capture/triage/policy/sweep**, **Skills Hub CRUD/import/sync/reset**, **Workspace Lint & safe auto-fix**, and **Unified Agent Memory recall/remember/verify/supersede/import/export**.
- **7 built-in prompts**: `render-html-dashboard`, `address-note-comments`, `summarize-knowledge-topic`, `diagram-to-canvas-or-mermaid`, `organize-inbox`, `lint-workspace`, and `consolidate-memories`.
- **13 resources & URI templates with live subscriptions**: `mote://notes/recent`, `mote://notes/{id}`, `mote://folders`, `mote://tags`, `mote://collections`, `mote://collections/{id}`, `mote://whiteboards`, `mote://whiteboards/{id}`, `mote://inbox`, `mote://skills`, `mote://skills/{slug}`, `mote://memory`, and `mote://graph` (via `resources/subscribe` → `notifications/resources/updated`).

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

When `mote serve` is running (strictly bound to `127.0.0.1:5230` with Host & Origin loopback guardrails):

```json
{
  "mcpServers": {
    "mote": {
      "url": "http://127.0.0.1:5230/mcp"
    }
  }
}
```

For agent workflows using the shell directly, sync Mote's 4 built-in skills from the desktop **Skills** view or via `mote skill sync` (canonical sources in [`skills/`](skills/)).

---

## Configuration

Precedence: `CLI Flags > MOTE_* Environment Variables > Defaults`

| Flag | Environment Variable | Default | Purpose |
|---|---|---|---|
| `--data` | `MOTE_DATA_DIR` / `MOTE_DATA` | `~/.mote` | Local vault directory (`mote.db`, `assets/`, `desktop.json`, `ui_prefs.json`, `skills_sync_local.json`) |
| `--addr` | `MOTE_ADDR` | `127.0.0.1:5230` | Local HTTP / REST / SSE / `/mcp` bind address |
| `--direct` | — | `false` | Force direct in-process SQLite WAL mode for CLI & MCP |
| `--server` | `MOTE_SERVER` | auto-detect | Explicit HTTP server URL for CLI & MCP |
| `--quicknote-hotkey` | `MOTE_QUICKNOTE_HOTKEY` | `Alt+Space` | Global Quick Note accelerator (editable or clearable in Settings) |
| — | `MOTE_SYNC_PASSPHRASE` | — | Non-interactive passphrase for `mote sync set` and `mote sync unlock` |
| — | `MOTE_NO_UPDATE_CHECK` | `false` | Set to `1` to disable automatic background update checks |

---

## Build from Source

Mote pairs a zero-CGO pure-Go sidecar/CLI (`cmd/mote-sidecar`, `cmd/mote`) with an ultra-lean Electron + React 19 + Tiptap v3 + Tailwind CSS v4 frontend (`desktop/`).

```bash
# Build Go sidecar + Electron renderer/main bundles (0 runtime node_modules)
make build-desktop

# Launch desktop app locally
make dev-desktop

# Build or install the standalone zero-GUI Go CLI + bundled Agent Skills
make build-cli
make install-cli

# Run the headless local REST/SSE/MCP server only
make serve

# Package extreme-minimized macOS arm64 Mote.app and ULMO .dmg
make package-macos

# Run Go (race), CLI, TypeScript, and Vitest unit tests
make test

# Run the 14-test real-Electron + Go Sidecar Playwright E2E suite
cd desktop && pnpm run test:e2e

# Run real-world size, memory & rendering smoothness benchmark
make bench
```

## License

[GNU AGPL v3.0](LICENSE) © 2026 Lynran. Free and open-source for local, personal, and internal use under AGPL-3.0; proprietary cloud/commercial licensing reserved by the copyright holder.
