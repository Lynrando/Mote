---
name: mote
description: Use when reading, searching (FTS5 or hybrid), creating, editing, transcluding, exporting, watching, opening deep links, or automating local Mote notes, interactive window.mote HTML blocks, revision history, folders, structured Collections, infinite whiteboards/canvases, Mermaid diagrams, comments, E2EE sync, or connecting via the Mote MCP server.
---

# Mote CLI & MCP Skill

Operate the user's local Mote knowledge base cleanly via the `mote` CLI (or the `mote mcp` stdio / `/mcp` HTTP server when MCP tools, prompts, and resources are already connected).

## 1. Prerequisites & Transport Model

1. Check binary availability: `command -v mote` (or `mote --version`).
   - If not installed, offer the standalone zero-GUI CLI install:
     ```bash
     curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install_cli.sh | bash
     ```
     or `go install -tags cli github.com/Lynrando/Mote/cmd/mote@latest`.
2. **Auto-Direct transport (zero config)**:
   - By default, `mote` probes `<data_dir>/server.json` or `http://127.0.0.1:5230` (<= 150ms). If the desktop app or `mote serve` is running, commands route over HTTP so open windows refresh live via SSE; otherwise `mote` opens `<data_dir>/mote.db` (SQLite WAL) directly in-process.
   - Global flags (accepted before or after subcommands):
     - `--json` — **Always pass `--json`** when reading IDs, block paths, properties, or multi-item results programmatically.
     - `--data <dir>` — Target a specific vault directory (env `MOTE_DATA_DIR`, default `~/.mote` or active desktop vault). Passing `--data` without `--server` uses direct local SQLite mode.
     - `--direct` — Force in-process SQLite WAL mode (skip HTTP probe).
     - `--server <url>` / `--token <tok>` — Strictly target an explicit HTTP server (`MOTE_SERVER` / `MOTE_TOKEN`) with no local fallback.

## 2. Core Guardrails

- **Prefer surgical block edits over full-note overwrites**: Notes with callouts, multi-column layouts, tables, LaTeX, native GPU Mermaid (`flowchart`, `sequenceDiagram`, `stateDiagram-v2`, `classDiagram`, `erDiagram`, `mindmap`, `gantt`, `pie`), transclusions (`![[Note]]`, `![[Note#Heading]]`, `![[Note#^blockId]]`), rendered HTML blocks (`htmlBlock`), inline comments, or embedded boards/collections should be inspected with `mote block ls <note> --json` and mutated via `mote block update|insert|append|convert|move|rm`. Use `mote update <id>` (which automatically records a revision snapshot) only when replacing the full Markdown body, and `mote append <id>` to add to the end.
- **Author interactive, theme-aware Live HTML Blocks (`window.mote`)**: HTML blocks (`<!-- mote:html -->...<!-- /mote:html -->` or `<!-- mote:html state=<base64url> -->` in Markdown; `--type html` / `--html` in CLI; `type: "htmlBlock"` in MCP) render directly as sandboxed visual components (`connect-src 'none'`; no external CDNs). Declare `color-scheme: light dark` with `--mote-bg`, `--mote-page-bg`, `--mote-fg`, `--mote-muted`, `--mote-card`, `--mote-border`, `--mote-accent`, `--mote-link`, `--mote-font-sans`, `--mote-font-mono` (and `mote-asset://<sha256>` for local vault images). Guard interactive calls with `if (window.mote)`:
  - `window.mote.getState()` / `window.mote.setState(patch, {replace})` — read/persist per-block JSON state (<= 64 KiB) directly into the note's `state=` marker.
  - `window.mote.navigate(target, {split})` — open `mote://...`, note IDs, or `[[Note Title]]` (also declarative `<a href="mote://...">` and `<a data-wikilink="Note Title">`, where `⌘`/`Ctrl`+Click opens in Split View).
  - `await window.mote.queryCollection(ref, {view, limit})` & `window.mote.onDataChange(fn)` — query live Collection records and auto-refresh when workspace data changes.
- **Pipe multi-line or dash-prefixed Markdown via stdin**: For `add`, `update`, `append`, `collection row add`, or `board from-mermaid`, pass `--file -` with a heredoc (`<<'EOF'`) so leading `- `, `---`, quotes, and code fences are never parsed as flags.
- **Always pass tags via `--tag` / top-level `tags` field**: Mote does **not** auto-extract inline `#tags` from Markdown body text (`#tokens` stay literal). Pass tags via `--tag` / `--add-tag` (CLI), the top-level `tags` / `add_tags` array (MCP), YAML frontmatter `tags:` (Markdown import), or the note header tag bar.
- **Short IDs & human refs work everywhere**: Notes, collections, views, properties, templates, boards, elements, comments, and revisions accept unambiguous short UUID prefixes (e.g. 8 chars); folders accept paths (`"Work/Backend"`); notes (in `open`/mentions/embeds), collections, templates, and boards also resolve by title/name.
- **Never use `--permanent` without explicit user confirmation**: Default `rm` commands soft-delete to Trash and are reversible via `restore` (`mote restore`, `mote folder restore`, `mote collection restore`, `mote board restore`). Always confirm before passing `--permanent`.
- **Hidden items are privacy-isolated in MCP by default**: Desktop Hidden Space (`⌘⇧H`) hides marked folders, notes, canvases, and collections from desktop foreground views and `⌘K` search. MCP discovery tools (`get_context_pack`, `search_notes`, `get_workspace_overview`, etc.) default to `hidden: "exclude"` so private items never leak into agent context automatically (pass `hidden: "all"` or `"only"` only when explicitly requested). Local CLI keeps `hidden: "all"` by default and supports `--hidden` / `--exclude-hidden`.
- **MCP vs CLI**: If `mote` MCP tools (16 streamlined tools: `get_context_pack`, `search_notes`, `get_note`, `recall_memories`, `get_workspace_overview`, `create_note`, `edit_note`, `edit_blocks`, `manage_memory`, `manage_inbox`, `manage_comments`, `manage_skills`, `manage_collections`, `manage_whiteboards`, `manage_media`, `manage_workspace`), prompts, or resource subscriptions are registered in your session, prefer calling them directly—start tasks with `get_context_pack` and use `get_note(view="outline"|"markdown", heading="...")` to minimize token usage; otherwise run `mote ... --json` via shell.

## 3. Command Quick Reference

### Notes, Hybrid Search, Mentions & Deep Links
```bash
mote ls [--inbox | --folder "Work" | --tag go | --pinned | --db | --trash] [--hidden | --exclude-hidden] [--limit 20] [--offset 0] --json
mote search "<query>" [--hybrid] [--folder "Work"] [--tag go] [--hidden | --exclude-hidden] [--limit 20] --json
mote show <id-prefix> --json
mote backlinks <id-prefix> [--unlinked] [--hidden | --exclude-hidden] --json
mote link-mention <source-ref> <target-ref> --json
mote open <mote://-url-or-note-ref> [--split] --json   # mote://note/<ref>, mote://collection/<ref>, mote://board/<ref>, mote://graph, mote://search?q=...

# Create (prefer heredoc + --file - for multi-line Markdown; supports ![[Note#Heading]] transclusion)
mote add --title "Sprint Plan" --folder "Work/Backend" --tag go,mcp [--hidden] --file - --json <<'EOF'
## Goals
- Ship standalone CLI
![[Architecture Spec#Storage]]
EOF

# Update full body or title (alias: edit) / append to bottom
mote update <id-prefix> --title "New Title" [--hidden[=false]] --file - --json <<'EOF'
Updated Markdown body
EOF
mote append <id-prefix> "Follow-up item #done" --json

# Organize, hide/unhide & soft-delete / restore
mote mv <id-prefix> --folder "Work/Archive"   # or --inbox | --db
mote tag <id-prefix> --add urgent --rm draft
mote pin <id-prefix> | mote unpin <id-prefix>
mote hide <id-prefix> | mote unhide <id-prefix>   # alias: mote note hide|unhide <id>
mote rm <id-prefix> && mote restore <id-prefix>
```

### Block-Level Editing & Revision History
```bash
mote block ls <note-ref> --json
mote block get <note-ref> <block-id-or-path> --json
mote block append <note-ref> "## Next Steps" --json
mote block append <note-ref> --type html --file - --json <<'EOF'
<div id="kpi" style="display:grid;grid-template-columns:repeat(2,1fr);gap:12px"></div>
<script>
  const st = window.mote ? window.mote.getState() : {};
  if (window.mote) window.mote.onDataChange(() => {/* refresh queryCollection */});
</script>
EOF
mote block insert <note-ref> --target <block-ref> --pos after "Paragraph text" --json
mote block update <note-ref> <block-ref> "Updated text" --json
mote block update <note-ref> <block-ref> --html '<div>Updated preview</div>' --json
mote block convert <note-ref> <block-ref> callout --variant info --emoji "💡" --json
mote block move <note-ref> <block-ref> --target <dest-ref> --pos before --json
mote block rm <note-ref> <block-ref> --json

mote history ls <note-ref> --json
mote history show <note-ref> <rev-prefix> --json
mote history restore <note-ref> <rev-prefix> --json
```

### Folders, Collections (Databases) & Templates
```bash
# Folders
mote folder ls [--hidden | --exclude-hidden] --json
mote folder create "Backend" --parent "Work" --icon "💻" [--hidden] --json
mote folder rename "Work/Backend" "Platform" --json
mote folder mv "Work/Platform" --root --json     # or --parent <ref>
mote folder hide "Work/Platform" && mote folder unhide "Work/Platform"
mote folder rm "Work/Platform" && mote folder restore "Work/Platform"

# Collections (alias: db) — schema, views (table|board|gallery|list|calendar), rows, and templates
mote collection ls [--include-embedded] [--include-deleted] [--hidden | --exclude-hidden] --json
mote collection show <col-ref> --json
mote collection create "Roadmap" --folder "Work" --template tasks [--hidden] --json
mote collection hide <col-ref> && mote collection unhide <col-ref>
mote collection prop add <col-ref> "Priority" --type select --options P0:rose,P1:amber,P2:blue --json
mote collection view add <col-ref> "Active" --type board --group-by Status --filter "Status:neq:Done" --json
mote collection view add <col-ref> "Schedule" --type calendar --json
mote collection row ls <col-ref> [--view "Active"] [--limit 50] --json
mote collection row add <col-ref> --title "Ship CLI" --set Status="In progress" --set Priority=P0 --json
mote collection row set <col-ref> <row-ref> Status=Done --json
mote collection template ls <col-ref> --json
mote collection template new <col-ref> [<tpl-ref>] --title "RFC: CLI" --prop Status="In progress" --json
```

### Whiteboards (Canvas), Live Watch, Comments, Export/Sync & MCP
```bash
# Whiteboards (alias: canvas) — shapes, orthogonal routing, and Mermaid <-> Canvas conversion
mote board ls [--hidden | --exclude-hidden] --json
mote board new "Architecture" --folder "Work" [--hidden] --json
mote board hide <board-ref> && mote board unhide <board-ref>
mote board attach <board-ref> <note-ref> --x 120 --y 80 --mode compact --json
mote board element add <board-ref> --type rect --text "SQLite WAL" --x 360 --y 100 --w 180 --h 70 --json
mote board element connect <board-ref> <from-elem> <to-elem> --label "writes" --routing orthogonal --json
mote board from-mermaid "Service Flow" --code 'flowchart LR; API-->DB[(SQLite)]' --json
mote board to-mermaid <board-ref> [--out ./flow.mmd] --json
mote board svg <board-ref> --out ./diagram.svg

# Inline/block/page comments & real-time NDJSON event watch
mote comment ls <note-ref> [--status open|resolved|all] --json
mote comment add <note-ref> "Verify edge case" --quote "exact snippet" --json
mote comment reply <thread-ref> "Handled in v0.2" --json
mote comment resolve <thread-ref> --json
mote watch [--events comment,note,collection,board,sync] [--note <note-ref>] [--max-events 1] [--timeout 5m]

# Single-note HTML/PDF export, full vault backup/import & E2EE sync (with 3-way block merge + GC)
mote export-note <note-ref> --out ./report.pdf [--format html|pdf] [--theme auto|light|dark] --json
mote export --out ./mote-backup.zip [--include-trash] --json
mote import ./path-to-md-dir-or-zip [--folder "Archive"] --json
mote sync [status | now | set <folder> --passphrase <pw> | unlock | lock | passwd | gc [--dry-run] [--keep-snapshots 2] | off] --json

# Inbox (Memos capture + 2-stage auto-lifecycle), Skills Hub, Workspace Lint & Unified Agent Memory
mote inbox ls [--state active|stale|all] --json
mote inbox add "Quick thought" [--tag idea] [--file -] --json
mote inbox move <id> --folder "Projects"   # or --collection "Roadmap" (clears expiration timer)
mote inbox snooze <id> [--days 7] --json
mote inbox sweep [--dry-run] --json
mote inbox policy [get | set --stale-days 7 --delete-days 30 --quick-note-default=true] --json

mote skill ls --json
mote skill show <slug> [--file SKILL.md] --json
mote skill create <slug> --description "..." [--file -] --json
mote skill sync [--skill <slug>|all] [--target agents,claude,codex,cursor,agy,opencode,all] [--prune] [--dry-run] --json
mote skill import <dir> [--slug <name>] --json
mote skill status [--target all] --json

mote lint [--scope all|links|structure|hygiene|inbox|memory] [--fix] [--dry-run] --json

mote memory ls [--kind Preference] [--scope Global|Project] [--project <name>] [--agent claude] [--status Active] --json
mote memory recall "<query>" [--project <name>] [--limit 10] --json
mote memory add "<summary>" [--kind Preference|Fact|Decision|Project|Workflow|Person|Rule] [--scope Global|Project] [--project <name>] [--agent claude] [--pin] [--file -] --json
mote memory supersede <old-id> --title "<new summary>" [--file -] --json
mote memory verify <id> --json
mote memory import --from claude|cursor|codex|agy|all --json
mote memory sync --target claude|codex|cursor|agy|all --json

# Full-coverage workspace management (Graph, Trash, Tags, Blobs, Config, Vaults & Status)
mote graph [--focus <note-ref>] [--hops 2] --json
mote trash ls --json && mote trash empty [--permanent] --json
mote tags ls --json && mote tags rename <old> <new> --json && mote tags rm <tag> --json
mote blob upload <file> --json && mote blob fetch-url <url> --json
mote config get --json && mote config set <key> <value> --json
mote vault ls --json && mote status --json

# MCP stdio server (full-coverage tools, prompts, and subscribable resources)
mote mcp [--direct] [--data <dir>]
```

## 4. Common Agent Workflows

- **Find and update a specific section in a rich note**:
  1. `mote search "<keywords>" --hybrid --json` → get note `id`.
  2. `mote block ls <id> --json` → locate target block `id` or hierarchical `path` (e.g. `2.1`).
  3. `mote block update <id> <block-ref> --file - --json <<'EOF' ... EOF` (or `block insert --target <ref> --pos after`).
  4. Roll back anytime via `mote history ls <id> --json` → `mote history restore <id> <rev-id>`.
- **Human–Agent comment iteration loop on a note or Live HTML Block**:
  1. Wait for feedback via `mote watch --events comment --note <id> --max-events 1 --timeout 10m` (or subscribe via MCP `resources/subscribe` on `mote://notes/<id>`).
  2. Read open threads (`mote comment ls <id> --status open --json` or MCP prompt `address-note-comments`), patch the anchored block via `mote block update`, and call `mote comment resolve <thread-id>`.
- **Connect knowledge graph edges from unlinked prose**:
  1. `mote backlinks <note-ref> --unlinked --json` (or MCP `get_note(id, include_unlinked=true)`) → inspect referring notes and snippets.
  2. `mote link-mention <source-ref> <target-ref> --json` (or MCP `edit_note(action="link_mention", ...)`) → safely convert plain-text mentions into `[[wikilinks]]`.
- **Add a tracked item to a Collection**:
  1. `mote collection show <col-ref> --json` → inspect exact property names, select option labels, and templates.
  2. Instantiate via `mote collection template new <col-ref> <tpl-ref> --title "..." --prop Key=Val --json` or `mote collection row add <col-ref> --title "..." --set Key=Val --json`.
- **Inspect or sync this Skill & upgrade CLI**:
  - `mote skill status --json` / `mote skill install --target agents` (also supports `claude`, `codex`, `cursor`, `agy`, `all`).
  - `mote upgrade --check --json` / `mote upgrade` (verifies SHA-256, atomically replaces binary, and syncs installed Agent Skills).

## 5. Deep Reference

For exhaustive flags (all structured block types, `window.mote` bridge methods & `state=` serialization, 8 GPU Mermaid families, native inline SVG diagrams, `![[Note#Heading]]` transclusion, `mote://` deep links, `mote watch` NDJSON schema, Collection filter operators, whiteboard routing/Mermaid conversion, `sync gc`, and the streamlined 16-tool + 7-prompt + subscribable-resource MCP catalog), read [`references/commands.md`](references/commands.md).
