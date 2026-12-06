---
name: mote
description: Use when reading, searching, creating, editing, organizing, exporting, or automating local Mote notes, block trees, revision history, folders, structured Collections (databases/views/properties/templates), infinite whiteboards/canvases, inline/page comments, or connecting via the Mote MCP server.
---

# Mote CLI & MCP Skill

Operate the user's local Mote knowledge base cleanly via the `mote` CLI (or the `mote mcp` stdio server when MCP tools are already connected).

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
     - `--data <dir>` — Target a specific vault directory (env `MOTE_DATA_DIR`, default `~/.mote`). Passing `--data` without `--server` uses direct local SQLite mode.
     - `--direct` — Force in-process SQLite WAL mode (skip HTTP probe).
     - `--server <url>` / `--token <tok>` — Strictly target an explicit HTTP server (`MOTE_SERVER` / `MOTE_TOKEN`) with no local fallback.

## 2. Core Guardrails

- **Prefer surgical block edits over full-note overwrites**: Notes with callouts, multi-column layouts, tables, LaTeX, Mermaid, rendered HTML blocks (`htmlBlock`), inline comments, or embedded boards/collections should be inspected with `mote block ls <note> --json` and mutated via `mote block update|insert|append|convert|move|rm`. HTML blocks render directly as live theme-aware visual previews (`--mote-fg`, `--mote-muted`, `--mote-card`, `--mote-border`, `--mote-accent`, `color-scheme: light dark`; local vault images can use `mote-asset://<sha256>`) using `<!-- mote:html -->...<!-- /mote:html -->` in Markdown or `type: "html"` in CLI/MCP, and users can attach block-level comments for iterative agent updates. Use `mote update <id>` (which automatically records a revision snapshot) only when replacing the full Markdown body, and `mote append <id>` to add to the end.
- **Pipe multi-line or dash-prefixed Markdown via stdin**: For `add`, `update`, `append`, or `collection row add`, pass `--file -` with a heredoc (`<<'EOF'`) so leading `- `, `---`, quotes, and code fences are never parsed as flags.
- **Pass tags via `--tag` / top-level `tags` field for clean bodies**: Mote extracts inline `#tags` from Markdown while preserving original body text verbatim. When importing or authoring structured notes/records, pass tags via `--tag` (CLI) or the top-level `tags` array (MCP) instead of appending trailing `#tag` lines to the Markdown body.
- **Short IDs & human refs work everywhere**: Notes, collections, views, properties, templates, boards, elements, comments, and revisions accept unambiguous short UUID prefixes (e.g. 8 chars); folders accept paths (`"Work/Backend"`); collections, templates, and boards also resolve by name.
- **Never use `--permanent` without explicit user confirmation**: Default `rm` commands soft-delete to Trash and are reversible via `restore` (`mote restore`, `mote folder restore`, `mote collection restore`, `mote board restore`). Always confirm before passing `--permanent`.
- **Hidden items are readable and controllable via CLI & MCP**: Desktop Hidden Space (`⌘⇧H`) hides marked folders, notes, canvases, and collections from desktop foreground views and `⌘K` search only. CLI and MCP retain full read access by default (`hidden: "all"`), return `hidden_at`/`hidden`/`effective_hidden` fields, support `--hidden` / `--exclude-hidden` (CLI) and `hidden: "all"|"only"|"exclude"` (MCP), and toggle visibility via `hide`/`unhide` commands or `hidden: true|false` (syncing live to the desktop app via SSE).
- **MCP vs CLI**: If `mote` MCP tools (`search_notes`, `get_note`, `insert_note_blocks`, `list_collections`, etc.) are already registered in your session, prefer calling them directly; otherwise run `mote ... --json` via shell.

## 3. Command Quick Reference

### Notes & Discovery
```bash
mote ls [--inbox | --folder "Work" | --tag go | --pinned | --db | --trash] [--hidden | --exclude-hidden] [--limit 20] [--offset 0] --json
mote search "<query>" [--folder "Work"] [--tag go] [--hidden | --exclude-hidden] [--limit 20] --json
mote show <id-prefix> --json
mote backlinks <id-prefix> [--hidden | --exclude-hidden] --json

# Create (prefer heredoc + --file - for multi-line Markdown)
mote add --title "Sprint Plan" --folder "Work/Backend" --tag go,mcp [--hidden] --file - --json <<'EOF'
## Goals
- Ship standalone CLI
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
<div style="display:grid;grid-template-columns:repeat(2,1fr);gap:12px">
  <div style="padding:12px;border:1px solid var(--mote-border);border-radius:10px;background:var(--mote-card)">
    <div style="color:var(--mote-muted);font-size:12px">MRR</div>
    <div style="font-size:22px;font-weight:700">$48.2K</div>
  </div>
</div>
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

# Collections (alias: db) — schema, views, rows, and collection templates
mote collection ls [--include-embedded] [--include-deleted] [--hidden | --exclude-hidden] --json
mote collection show <col-ref> --json
mote collection create "Roadmap" --folder "Work" --template tasks [--hidden] --json
mote collection hide <col-ref> && mote collection unhide <col-ref>
mote collection prop add <col-ref> "Priority" --type select --options P0:rose,P1:amber,P2:blue --json
mote collection view add <col-ref> "Active" --type board --group-by Status --filter "Status:neq:Done" --json
mote collection row ls <col-ref> [--view "Active"] [--limit 50] --json
mote collection row add <col-ref> --title "Ship CLI" --set Status="In progress" --set Priority=P0 --json
mote collection row set <col-ref> <row-ref> Status=Done --json
mote collection template ls <col-ref> --json
mote collection template new <col-ref> [<tpl-ref>] --title "RFC: CLI" --prop Status="In progress" --json
```

### Whiteboards (Canvas), Comments, Import/Export & MCP
```bash
# Whiteboards (alias: canvas)
mote board ls [--hidden | --exclude-hidden] --json
mote board new "Architecture" --folder "Work" [--hidden] --json
mote board hide <board-ref> && mote board unhide <board-ref>
mote board attach <board-ref> <note-ref> --x 120 --y 80 --mode compact --json
mote board element add <board-ref> --type rect --text "SQLite WAL" --x 360 --y 100 --w 180 --h 70 --json
mote board element connect <board-ref> <from-elem> <to-elem> --label "writes" --json
mote board svg <board-ref> --out ./diagram.svg

# Inline & page comments
mote comment ls <note-ref> [--status open|resolved|all] --json
mote comment add <note-ref> "Verify edge case" --quote "exact snippet" --json
mote comment reply <thread-ref> "Handled in v0.2" --json
mote comment resolve <thread-ref> --json

# Backup, import & end-to-end encrypted folder sync (local SQLite stays plaintext in ~/.mote)
mote export --out ./mote-backup.zip [--include-trash] --json
mote import ./path-to-md-dir-or-zip [--folder "Archive"] --json
mote sync [status | now | set <folder> --passphrase <pw> | unlock | lock | passwd | off] --json

# MCP stdio server (for agent host configs)
mote mcp [--direct] [--data <dir>]
```

## 4. Common Agent Workflows

- **Find and update a specific section in a rich note**:
  1. `mote search "<keywords>" --json` → get note `id`.
  2. `mote block ls <id> --json` → locate target block `id` or hierarchical `path` (e.g. `2.1`).
  3. `mote block update <id> <block-ref> --file - --json <<'EOF' ... EOF` (or `block insert --target <ref> --pos after`).
  4. If anything went wrong, roll back via `mote history ls <id> --json` → `mote history restore <id> <rev-id>`.
- **Add a tracked item to a Collection**:
  1. `mote collection show <col-ref> --json` → inspect exact property names, select option labels, and templates.
  2. If a template exists, use `mote collection template new <col-ref> <tpl-ref> --title "..." --prop Key=Val --json`; otherwise `mote collection row add <col-ref> --title "..." --set Key=Val --json`.
- **Inspect or sync this Skill & upgrade CLI**:
  - `mote skill status --json` / `mote skill install --target agents` (also supports `claude`, `codex`, `cursor`, `agy`, `all`).
  - `mote upgrade --check --json` / `mote upgrade` (checks GitHub Releases, verifies SHA-256, atomically replaces binary, and syncs installed Agent Skills).

## 5. Deep Reference

For exhaustive flags (all 17 block types, Collection filter operators, property types, whiteboard element styling, comment scopes, standalone templates, and the complete MCP tool & resource catalog), read [`references/commands.md`](references/commands.md).
