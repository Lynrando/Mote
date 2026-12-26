# Mote CLI & MCP Full Reference

Consult this reference when you need exact flags, supported enum values, `window.mote` bridge APIs, deep link formats, or MCP tool/prompt/resource names beyond `SKILL.md`.

## Global Flags & Environment Variables

| Flag | Env Var | Default | Behavior |
|---|---|---|---|
| `--data <dir>` | `MOTE_DATA_DIR`, `MOTE_DATA` | `~/.mote` (or active desktop vault) | Local vault directory (`mote.db`, `assets/`). Passing `--data` without `--server` forces local direct mode. |
| `--direct` | — | `false` | Always open local SQLite WAL in-process; skips the 150ms local server HTTP probe. |
| `--server <url>` | `MOTE_SERVER` | auto (`server.json` or `http://127.0.0.1:5230`) | Explicitly target an HTTP server; disables local direct fallback unless `--direct` is also set. |
| `--token <tok>` | `MOTE_TOKEN` | empty | Optional Bearer token for HTTP requests. |
| `--json` | — | `false` | Emit pretty-printed JSON to stdout (`mote watch` always emits compact NDJSON lines). |

## Search, Unlinked Mentions, Transclusion, Deep Links & Export

- **Hybrid & FTS5 Search**:
  - `mote search <query> [--hybrid] [--folder <path|id>] [--tag <tag>] [--hidden | --exclude-hidden] [--limit 20] [--offset 0] [--json]`
  - Default mode runs strict all-terms FTS5 trigram matching; `--hybrid` enables local OR-term recall + character 3-gram and word TF-IDF cosine reranking (zero external APIs).
- **Backlinks & Unlinked Mentions**:
  - `mote backlinks <note-ref> [--unlinked] [--hidden | --exclude-hidden] [--json]` — returns incoming backlinks + outgoing wikilinks, or (with `--unlinked`) plain-text mentions of the note's title (word-boundary aware for Latin/ASCII, natural boundary for CJK) not yet in `note_links`.
  - `mote link-mention <source-ref> <target-ref> [--json]` — converts unlinked plain-text mentions of `<target-ref>`'s title inside `<source-ref>` into resolved `[[wikilink]]` `noteLink` nodes (skipping code blocks, inline code, and existing links) and records a revision snapshot.
- **Block Transclusion (`moteEmbed`)**:
  - Author directly in Markdown (or via `/embed` and `![[` in Desktop):
    - `![[Note Title]]` — embed full note preview
    - `![[Note Title#Heading]]` — embed a specific heading section
    - `![[Note Title#^blockId]]` — embed a specific block by ID
  - Round-trips losslessly in Markdown and appears in `mote block ls --json` as `type: "moteEmbed"` with `attrs: {"target", "heading", "blockId"}` (standard Markdown images `![alt](url)` remain regular images).
- **`mote://` Deep Links & `mote open`**:
  - `mote open <mote://-url-or-note-ref> [--split] [--json]` — opens the destination in a running Mote Desktop window via local IPC (`--split` opens in Side-by-Side Split View), or resolves and prints the canonical `mote://` URL when headless/offline.
  - Canonical URI forms:
    - `mote://note/<ref>[?block=<id>&heading=<h>&split=1]` (also `#<heading>` fragment; alias `mote://notes/<ref>`)
    - `mote://collection/<ref>[?view=<v>&row=<r>&split=1]` (aliases `mote://collections/<ref>`, `mote://db/<ref>`)
    - `mote://board/<ref>[?split=1]` (aliases `mote://canvas/<ref>`, `mote://whiteboards/<ref>`)
    - `mote://graph[?note=<ref>]`
    - `mote://search?q=<query>`
    - `mote://home`
- **Single-Note & Full-Vault Export**:
  - `mote export-note <note-ref> --out <file.html|file.pdf> [--format html|pdf] [--theme auto|light|dark] [--json]` — exports a single note as a self-contained HTML file (with `--mote-*` Light/Dark CSS, inline `<svg>` Mermaid/LaTeX, and base64 images) or a pure-Go multi-page PDF. Format auto-infers from `--out` extension when `--format` is omitted.
  - `mote export --out <backup.zip> [--include-trash] [--json]` — full lossless Markdown + assets + whiteboards `.zip` archive.

## Real-Time Event Stream (`mote watch`)

```bash
mote watch [--events comment,note,collection,board,sync] [--note <note-ref>] [--max-events N] [--timeout <dur>]
```

- Streams compact NDJSON lines (`{"seq":1,"entity":"comment","id":"<note-id>","action":"upsert"}`) flushed immediately after each event.
- Connects to `GET /api/v1/events` (SSE) when Desktop or `mote serve` is running, and automatically falls back to direct SQLite WAL polling (`400ms` interval) when offline or `--direct` is set.
- Event category filters (`--events`): `comment`, `note`, `collection` (matches `database`/`property`/`view`), `board` (matches `whiteboard`), `sync` (matches workspace sync events).
- Bounded agent runs: combine `--max-events 1` and `--timeout 5m` to wait cleanly without indefinite hanging.

## Block Types, GPU Mermaid & `window.mote` Bridge (`mote block`)

Subcommands: `ls`, `get`, `append`, `insert`, `update`, `convert`, `move`, `rm`.

- **Supported `--type` values**:
  `paragraph`, `heading`, `toggleHeading`, `toggleBlock`, `bulletList`, `orderedList`, `taskList`, `blockquote`, `callout`, `codeBlock`, `mermaid`, `blockMath`, `htmlBlock` (alias `html`), `table`, `horizontalRule`, `columnList`, `moteCollection`, `moteWhiteboard` (plus `moteEmbed` via `![[Note#Heading]]` Markdown).
- **Position flags (`insert` / `move`)**:
  - `--target <block-id-or-path>` (e.g., `0`, `2.1`, or block ID from `mote block ls --json`)
  - `--pos <start|end|before|after|inside>` (`append` defaults to `end`; `insert` with `--target` defaults to `after`)
  - `--col-index <N>` — target 0-based column when inserting `--pos inside` a `columnList`
- **Structured block flags (`append` / `insert` / `update` / `convert`)**:
  - Heading / toggle heading: `--level <1-4>`, `--open <true|false>`
  - Code / Mermaid: `--lang <go|ts|mermaid|...>`, `--code <source>`
  - **8 Native GPU Mermaid Diagram Families** (rendered natively on GPU & exported as crisp `<svg>`):
    `flowchart` (`TD`/`LR`, subgraphs, shapes), `sequenceDiagram` (`participant`, `actor`, `->>`, `-->>`, `loop`, `alt`/`else`, `opt`, `Note over`), `stateDiagram-v2` (`[*]`, composite states, transitions), `classDiagram` (stereotypes, fields/methods, `<|--`, `*--`, `-->`), `erDiagram` (entity attributes `type name PK/FK/UK "comment"` & crow's-foot `||--o{`), `mindmap` (indented topic tree), `gantt` (`title`, `dateFormat`, `section`, tasks), and `pie` (`pie showData`, `"Label" : value`).
  - Block math: `--latex <expr>`
  - Callout: `--variant <info|tip|warn|note>`, `--emoji <char>`, `--hue <token>` (`update` only)
  - Task list: `--checked <true|false>`
  - Columns / table: `--cols <2-4>`, `--ratios <0.4,0.6>`
  - Embedded blocks: `--collection <col-ref>`, `--board <board-ref>`, `--title <text>`, `--height <px>` (`update` only)
  - Body source: `--content <text>`, `--file <path>` (use `-` for stdin)
- **Live HTML Blocks & `window.mote` Interactive Bridge**:
  - CLI/MCP: `--type html` or `--html <raw-html>` (`type: "htmlBlock"`, `html: "..."`).
  - Markdown serialization: `<!-- mote:html -->` ... `<!-- /mote:html -->` when stateless, or `<!-- mote:html state=<base64url-json> -->` ... `<!-- /mote:html -->` when interactive per-block state is persisted.
  - Theme CSS tokens (`color-scheme: light dark`): `--mote-bg`, `--mote-page-bg`, `--mote-fg`, `--mote-muted`, `--mote-card`, `--mote-border`, `--mote-accent`, `--mote-link`, `--mote-font-sans`, `--mote-font-mono`. Local vault blobs resolve via `mote-asset://<sha256>`.
  - Sandboxed (`connect-src 'none'`; no external network/CDNs). Interactive host bridge methods on `window.mote` (guard with `if (window.mote)`):
    - `window.mote.getState()` → returns a deep-cloned JSON object of persisted block state (defaults to `{}`).
    - `window.mote.setState(patch, { replace?: boolean })` → shallow-merges `patch` into object state (or replaces completely when `{replace: true}`), enforces a `64 KiB` JSON limit, persists into the block's `state` attribute, and refreshes the Retina snapshot.
    - `window.mote.navigate(target, { split?: boolean })` → opens `mote://...` URLs, note UUIDs/prefixes, or `[[Note Title]]` targets (`split: true` opens in Split View). Clicking `<a href="mote://...">` or any element with `data-wikilink="Note Title"` triggers `navigate` automatically (`⌘`/`Ctrl`+Click sets `split: true`).
    - `await window.mote.queryCollection(collectionRef, { view?: string, limit?: number, timeoutMs?: number })` → executes a live read-only query against a local Collection and resolves with JSON records.
    - `window.mote.onDataChange(fn)` / `window.mote.onThemeChange(fn)` → registers a listener invoked whenever workspace records or Light/Dark theme change (returns an unsubscribe function).

## Collections (`mote collection` / `mote db`)

### Collection CRUD
- `mote collection ls [--include-embedded] [--include-deleted] [--hidden | --exclude-hidden] [--json]`
- `mote collection create <name> [--folder <ref>] [--icon <emoji>] [--description <text>] [--layout right_details|top_inline] [--template blank|tasks|reading|tracker|instant] [--embedded] [--hidden] [--json]`
- `mote collection show <col-ref> [--json]`
- `mote collection update <col-ref> [--name <n>] [--icon <e>] [--description <d>] [--folder <ref>|--root] [--layout right_details|top_inline] [--embedded] [--hidden[=false]] [--sort-order <tok>] [--json]`
- `mote collection hide <col-ref> [--json]` / `mote collection unhide <col-ref> [--json]`
- `mote collection rm <col-ref> [--permanent] [--json]`
- `mote collection restore <col-ref> [--json]`

### Properties (`mote collection prop`)
- **Types**: `text`, `number`, `select`, `multi_select`, `status`, `date`, `checkbox`, `url`, `email`, `phone`, `created_time`, `updated_time` (`last_edited_time` accepted as alias).
- **Option colors**: append `:<color>` to `--options` or `--add-options` labels using `blue`, `green`, `amber`, `purple`, `rose`, `slate`, `emerald`, `violet`, `teal`, `orange` (e.g. `--options "Todo:slate,Doing:blue,Done:green"`).
- **Visibility**: `always_show`, `hide_when_empty`, `always_hide`.
- Commands:
  - `prop ls <col-ref>`
  - `prop add <col-ref> <name> --type <type> [--options a:blue,b:green] [--visibility <vis>]`
  - `prop update <col-ref> <prop-ref> [--name ...] [--type ...] [--options ...] [--add-options ...] [--visibility ...] [--sort-order ...]`
  - `prop rm <col-ref> <prop-ref> [--permanent]`

### Views (`mote collection view`)
- **Layouts (`--type`)**: `table`, `board`, `gallery`, `list`, `calendar`.
- **Filter rule syntax (`--filter`, repeatable)**: `<prop>:<op>[:<value>]` with `--match and|or`.
- **Sort rule syntax (`--sort`, repeatable/CSV)**: `<prop>[:asc|desc]`.
- Commands:
  - `view ls <col-ref>`
  - `view add <col-ref> <name> [--type table|board|gallery|list|calendar] [--group-by <prop>] [--match and|or] [--filter ...] [--sort ...] [--visible-props p1,p2]`
  - `view update <col-ref> <view-ref> [--name ...] [--type table|board|gallery|list|calendar] [--group-by <prop>|--clear-group-by] [--match and|or] [--filter ...|--clear-filters] [--sort ...|--clear-sorts] [--visible-props ...|--clear-visible-props]`
  - `view duplicate <col-ref> <view-ref> [--name <new-name>]`
  - `view reorder <col-ref> <v1,v2,...>`
  - `view rm <col-ref> <view-ref> [--permanent]`

### Records (`mote collection row`)
- `row ls <col-ref> [--view <view-ref>] [--limit 50] [--offset 0]`
- `row show <col-ref> <row-ref>`
- `row add <col-ref> --title "<t>" [--set Prop=Val ...] [--content "..." | --file <path|->] [--tag t1,t2] [--pin]`
- `row set <col-ref> <row-ref> Prop=Val ... [--set Prop=Val ...] [--title "<t>"] [--content "..."]`
- `row unset <col-ref> <row-ref> <prop>...`
- `row rm <col-ref> <row-ref> [--permanent]`

### Collection Templates (`mote collection template`)
Title patterns support `@Today`, `@Now`, `@Time`, and `@Weekday`.
- `template ls <col-ref>`
- `template get <col-ref> <tpl-ref>`
- `template create <col-ref> <name> [--title-pattern "..."] [--icon ...] [--desc ...] [--content ... | --file <path|->] [--prop Key=Val ...] [--from-note <ref>] [--default]`
- `template update <col-ref> <tpl-ref> [--name ...] [--title-pattern ...] [--icon ...] [--desc ...] [--content ... | --file ...] [--prop Key=Val ...] [--unset Key ...] [--default|--no-default]`
- `template duplicate <col-ref> <tpl-ref>`
- `template set-default <col-ref> (<tpl-ref> | --clear)`
- `template rm <col-ref> <tpl-ref> [--permanent]`
- `template new <col-ref> [<tpl-ref>] [--title ...] [--prop Key=Val ...] [--tag t1,t2] [--pin]` (omitting `<tpl-ref>` uses the Collection's default template)

## Standalone Templates (`mote template`)

- `mote template ls [--scope note|database|any]`
- `mote template show <tpl-ref>`
- `mote template create <name> [--content ... | --file <path|->] [--scope note|database|any] [--icon ...] [--desc ...] [--title-pattern ...] [--from-note <ref>] [--tag t1,t2]`
- `mote template update <tpl-ref> [--name ...] [--content ... | --file ...] [--scope ...] [--icon ...] [--desc ...] [--title-pattern ...] [--tag ...]`
- `mote template rm <tpl-ref> [--permanent]`
- `mote template use <tpl-ref> [--title ...] [--folder <ref> | --db] [--tag t1,t2] [--pin]`

## Whiteboards (`mote board` / `mote canvas`)

- Board ops:
  - `ls [--include-embedded] [--include-deleted] [--hidden | --exclude-hidden]`
  - `new <title> [--folder <ref>] [--pin] [--hidden] [--embedded]`
  - `show <ref>`, `rename <ref> <new-title>`, `mv <ref> (--folder <ref> | --root)`, `pin <ref>`, `unpin <ref>`, `hide <ref>`, `unhide <ref>`
  - `svg <ref> [--out <file.svg>]`
  - `from-mermaid [<title>] [--file <path|->] [--code <src>] [--folder <ref>] [--into <board-ref>] [--json]` — converts Mermaid diagram source into positioned Canvas shapes and connectors (appending below existing elements when `--into` targets a non-empty board).
  - `to-mermaid <board-ref> [--out <file.mmd>] [--json]` — exports a Canvas scene back into clean `flowchart` Mermaid syntax.
  - `clear <ref>`, `attach <board-ref> <note-ref> [--x N] [--y N] [--mode compact|expanded]`, `detach <board-ref> <note-ref>`, `rm <ref> [--permanent]`, `restore <ref>`
- Element ops (`mote board element`):
  - `ls <board-ref>`
  - `add <board-ref> --type <rect|ellipse|diamond|frame|sticky|text|line|arrow|pen|noteCard> [--text ...] [--title ...] [--label ...] [--x N] [--y N] [--w N] [--h N] [--fill ...] [--stroke ...] [--stroke-width N] [--stroke-style solid|dashed] [--tone sun|mint|sky|rose|sand] [--note <note-ref>] [--mode compact|expanded] [--routing straight|curved|orthogonal]`
  - `update <board-ref> <elem-ref> [...] [--routing straight|curved|orthogonal] [--z-index N]`
  - `connect <board-ref> <from-elem> <to-elem> [--type arrow|line] [--label ...] [--from-anchor top|right|bottom|left|center] [--to-anchor ...] [--routing straight|curved|orthogonal] [--style solid|dashed] [--color ...] [--stroke-width N] [--start-arrowhead none|arrow] [--end-arrowhead none|arrow]`
  - `rm <board-ref> <elem-ref>`
- Desktop Canvas interaction capabilities: obstacle-aware `orthogonal` connector routing, element grouping/ungrouping (`⌘G` / `⌘⇧G`), locking (`⌘⇧L`), auto-layout (`⌘⇧A`), mindmap quick-branching (`Tab` creates connected child, `Enter` creates sibling when a single node is selected), and Frame Presentation Mode (`⌘⌥P`, stepping frames ordered by numeric title prefix `1. ...` or top-to-bottom / left-to-right spatial bands).

## Comments (`mote comment`)

- `ls <note-ref> [--status open|resolved|all]`
- `show <thread-ref>`
- `add <note-ref> <text...> [--quote "<exact-snippet>"] [--block <block-id>] [--scope page|inline|block] [--author "<name>"]`
- `reply <thread-ref> <text...> [--author "<name>"]`
- `edit <msg-ref> <text...>`
- `resolve <thread-ref> [--actor "<name>"]` / `reopen <thread-ref> [--actor "<name>"]`
- `rm <thread-or-msg-ref>`

## Sync Folder (`mote sync`)

Local SQLite (`mote.db`) and local assets always stay plaintext on local disk (`~/.mote` by default), so all `mote` CLI and `mote mcp` commands read and write plaintext seamlessly. All OpLog chunks (`.moteop`), snapshots (`.motesnap`), and attachments (`.moteblob`) written to the Sync Folder are end-to-end encrypted with `XChaCha20-Poly1305` (wrapped via `Argon2id` passphrase + `MOTE-XXXX-…` recovery key; unwrapped machine key cached locally at `~/.mote/keys/<vault_id>.key`). Concurrent note edits across devices reconcile automatically via **block-level 3-way ProseMirror merge** (aligning blocks by stable `attrs.id` or canonical structural LCS so disjoint block edits, insertions, appends, and deletions merge cleanly, preserving a conflict copy in history only when two devices edit the exact same block incompatibly).

- `mote sync status [--json]` — show sync state (`idle`/`locked`/`syncing`/`error`), encryption & lock status, Sync Folder path, local DB path, device/vault IDs, last sync time, and pending ops.
- `mote sync [now] [--json]` — trigger an immediate encrypted Push + Pull + Blob sync pass.
- `mote sync set <folder> [--passphrase <pw> | --recovery-key <rk> | --passphrase-stdin] [--json]` — initialize a new encrypted Sync Folder (min 8-char passphrase; returns one-time `recovery_key`) or unlock/connect an existing encrypted Sync Folder (also honors `MOTE_SYNC_PASSPHRASE`).
- `mote sync unlock [--passphrase <pw> | --recovery-key <rk> | --passphrase-stdin] [--json]` — unlock a locked Sync Folder on this machine and immediately flush queued local edits.
- `mote sync lock [--json]` — clear this machine's cached vault key and pause remote Push/Pull while keeping local CLI/MCP plaintext editing and outbox queueing active.
- `mote sync passwd (--passphrase <new_pw> | --passphrase-stdin) [--rotate-recovery] [--json]` — rotate the sync passphrase in `manifest.json` in `O(1)` without re-uploading chunks or blobs (never reads `MOTE_SYNC_PASSPHRASE`).
- `mote sync gc [--dry-run] [--keep-snapshots N] [--json]` — compact and garbage-collect superseded encrypted snapshots (retaining at least `--keep-snapshots`, default `2`), compacted `.moteop` chunks, and unreferenced `.moteblob` files (`--dry-run` reports reclaimable counts and bytes without deleting).
- `mote sync off [--json]` — disconnect folder sync and return to local-only mode without deleting any local notes or encrypted sync files.

## MCP Server (`mote mcp`)

Run via stdio (`mote mcp [--direct] [--data <dir>] [--server <url>]`) or Streamable HTTP (`POST`/`GET` `http://127.0.0.1:5230/mcp`, protocol `2025-06-18` & `2025-03-26`). Exposes **16 streamlined annotated tools** (5 read-only discovery/context tools + 11 action-routed mutation tools, with backward-compatible legacy aliases), **7 prompts**, and **8 subscribable resources**.

- **Read-Only Discovery & Context (5)**:
  - `get_context_pack` — budget-aware single-call bundle (`query`, `project`, `folder`, `max_chars` default `12000`, `hidden`) combining active/pinned Memories, top hybrid-matched note sections (`matched_heading`), and matching Skill summaries.
  - `search_notes` — hybrid (`mode: "hybrid"` default) or FTS5 search with `snippet` and `matched_heading`; omit `query` to list notes.
  - `get_note` — progressive disclosure (`view: "markdown" | "outline" | "blocks" | "full"`, `heading` section slicing, `max_chars`, `include_links`, `include_unlinked`, `include_comments`).
  - `recall_memories` — relevance-ranked Agent Memory recall (`query`, `project`, `kind`, `status`, `source_agent`, `pinned_only`, `mode: "recall" | "list"`).
  - `get_workspace_overview` — `action: "status" | "folders" | "tags" | "graph" | "trash" | "lint" | "templates" | "get_template" | "sync_status" | "vaults" | "config"`.
- **Note & Block Authoring (3)**:
  - `create_note` — create from Markdown (supports ```mermaid, ```svg or raw `<svg>...</svg>`, LaTeX, callouts, toggles, and `htmlBlock`) or instantiate a `template`.
  - `edit_note` — `action: "append" | "update_meta" | "delete" | "restore" | "link_mention" | "export" | "import_markdown" | "list_revisions" | "get_revision" | "create_revision" | "restore_revision"`.
  - `edit_blocks` — surgical block edits (`action: "list" | "get" | "insert" | "update" | "convert" | "move" | "delete"`), including native inline SVG (`{"type": "svg", "svg": "<svg ...>"}`), Mermaid, `htmlBlock`, `callout`, `toggleBlock`, `toggleHeading`, `table`, and math.
- **Agent Context Spaces (4)**:
  - `manage_memory` — `action: "remember" | "update" | "supersede" | "verify" | "delete" | "import" | "export"`.
  - `manage_inbox` — `action: "list" | "capture" | "triage" | "move" | "archive" | "restore_active" | "trash" | "promote_memory" | "snooze" | "sweep" | "get_policy" | "update_policy"`.
  - `manage_comments` — `action: "list" | "get" | "create" | "reply" | "edit" | "resolve" | "delete"`.
  - `manage_skills` — `action: "list" | "get" | "create" | "update" | "delete" | "sync" | "sync_status" | "import" | "reset_builtin"`.
- **Structured Spaces & Workspace Ops (4)**:
  - `manage_collections` — `action: "list" | "get" | "create" | "update" | "delete" | "restore" | "list_records" | "create_record" | "upsert_records" | "update_record" | "delete_record" | "create_property" | "update_property" | "delete_property" | "create_view" | "update_view" | "duplicate_view" | "reorder_views" | "delete_view" | "list_templates" | "get_template" | "create_template" | "update_template" | "duplicate_template" | "set_default_template" | "delete_template" | "instantiate_template"`.
  - `manage_whiteboards` — `action: "list" | "get" | "create" | "update" | "delete" | "restore" | "attach_note" | "detach_note" | "list_elements" | "add_element" | "update_element" | "connect_elements" | "delete_element" | "clear_elements" | "from_mermaid" | "to_mermaid"`.
  - `manage_media` — `action: "upload" | "create_upload_url" | "fetch_url"`.
  - `manage_workspace` — `action: "create_folder" | "update_folder" | "delete_folder" | "restore_folder" | "rename_tag" | "delete_tag" | "create_template" | "update_template" | "delete_template" | "apply_lint_fixes" | "empty_trash" | "trigger_sync" | "run_sync_gc" | "export_zip" | "update_config" | "open_in_app" | "seed_demo"`.
- **Rich Markdown Authoring**: Native Callouts via `> [!INFO|TIP|WARNING|NOTE]` or `> 💡 ...` / `> ⚠️ ...`; native Toggles via `<details><summary>Title</summary>...</details>`, `>+ Summary`, `># Heading`, or `::: toggle`; native SVG diagrams via ```svg or standalone `<svg>...</svg>`; block transclusion via `![[Note]]`, `![[Note#Heading]]`, or `![[Note#^blockId]]`; interactive HTML blocks via `<!-- mote:html -->...<!-- /mote:html -->`. Always attach tags via the top-level `tags` array (`--tag` in CLI); `#tokens` in Markdown bodies stay literal.
- **Visibility & Hidden Space**: Discovery/read tools (`get_context_pack`, `search_notes`, `get_note`, `get_workspace_overview`, `manage_collections(action="list")`, `manage_whiteboards(action="list")`) accept optional `hidden?: "exclude" | "all" | "only"` and **default to `"exclude"`** so Hidden Space items never leak into agent context automatically. Mutation tools (`create_note`, `edit_note`, `manage_workspace`, `manage_collections`, `manage_whiteboards`) accept optional `hidden?: boolean`.
- **Prompts (`prompts/list`, `prompts/get`)**:
  - `render-html-dashboard` (`goal` required; optional `note_id`, `collection`) — injects `--mote-*` CSS tokens, `window.mote` bridge rules, target note metadata, and live Collection property/view schema.
  - `address-note-comments` (`note_id` required) — bundles the note's structured block tree with all open `inline`, `block`, and `page` comment threads for surgical `edit_blocks` updates and `manage_comments(action="resolve")`.
  - `summarize-knowledge-topic` (`query` required; optional `folder`) — runs local hybrid search and supplies top matching notes for `[[wikilink]]`-cited synthesis.
  - `diagram-to-canvas-or-mermaid` (`topic` required; optional `format: "mermaid" | "canvas" | "svg" | "auto"`) — guides authoring across all 8 native GPU Mermaid families, structured Canvas scenes, or inline SVG diagrams.
  - Plus `triage-inbox`, `curate-memory`, and `audit-workspace-lint` workflow prompts.
- **Resources & Live Subscriptions (`resources/list`, `resources/read`, `resources/subscribe`, `resources/unsubscribe`)**:
  - URIs: `mote://notes/recent`, `mote://notes/{id}`, `mote://folders`, `mote://tags`, `mote://collections`, `mote://collections/{id}`, `mote://whiteboards`, `mote://whiteboards/{id}`.
  - Subscribing to any `mote://` resource URI streams JSON-RPC `notifications/resources/updated` (`{"uri": "..."}`) whenever matching local notes, comments, folders, tags, collections, whiteboards, or sync state change (isolated per session across stdio and Streamable HTTP).
