# Mote CLI & MCP Full Reference

Consult this reference when you need exact flags, supported enum values, or MCP tool names beyond the quick reference in `SKILL.md`.

## Global Flags & Environment Variables

| Flag | Env Var | Default | Behavior |
|---|---|---|---|
| `--data <dir>` | `MOTE_DATA_DIR`, `MOTE_DATA` | `~/.mote` | Local vault directory (`mote.db`, `assets/`). Passing `--data` without `--server` forces local direct mode. |
| `--direct` | — | `false` | Always open local SQLite WAL in-process; skips the 150ms local server HTTP probe. |
| `--server <url>` | `MOTE_SERVER` | auto (`server.json` or `http://127.0.0.1:5230`) | Explicitly target an HTTP server; disables local direct fallback unless `--direct` is also set. |
| `--token <tok>` | `MOTE_TOKEN` | empty | Optional Bearer token for HTTP requests. |
| `--json` | — | `false` | Emit pretty-printed JSON to stdout. |

## Block Types & Flags (`mote block`)

Subcommands: `ls`, `get`, `append`, `insert`, `update`, `convert`, `move`, `rm`.

- **Supported `--type` values**:
  `paragraph`, `heading`, `toggleHeading`, `toggleBlock`, `bulletList`, `orderedList`, `taskList`, `blockquote`, `callout`, `codeBlock`, `mermaid`, `blockMath`, `htmlBlock` (alias `html`), `table`, `horizontalRule`, `columnList`, `moteCollection`, `moteWhiteboard`.
- **Position flags (`insert` / `move`)**:
  - `--target <block-id-or-path>` (e.g., `0`, `2.1`, or block ID from `mote block ls --json`)
  - `--pos <start|end|before|after|inside>` (`append` defaults to `end`; `insert` with `--target` defaults to `after`)
  - `--col-index <N>` — target 0-based column when inserting `--pos inside` a `columnList`
- **Structured block flags (`append` / `insert` / `update` / `convert`)**:
  - Heading / toggle heading: `--level <1-4>`, `--open <true|false>`
  - Code / Mermaid: `--lang <go|ts|mermaid|...>`, `--code <source>`
  - Block math: `--latex <expr>`
  - Rendered HTML block (pure-preview in Desktop, theme vars `--mote-bg/fg/muted/card/border/accent` + `color-scheme: light dark`): `--type html` or `--html <raw-html>` (or Markdown `<!-- mote:html -->...<!-- /mote:html -->`)
  - Callout: `--variant <info|tip|warn|note>`, `--emoji <char>`, `--hue <token>` (`update` only)
  - Task list: `--checked <true|false>`
  - Columns / table: `--cols <2-4>`, `--ratios <0.4,0.6>`
  - Embedded blocks: `--collection <col-ref>`, `--board <board-ref>`, `--title <text>`, `--height <px>` (`update` only)
  - Body source: `--content <text>`, `--file <path>` (use `-` for stdin)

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
- **Layouts (`--type`)**: `table`, `board`, `gallery`, `list`.
- **Filter rule syntax (`--filter`, repeatable)**: `<prop>:<op>[:<value>]` with `--match and|or`.
- **Sort rule syntax (`--sort`, repeatable/CSV)**: `<prop>[:asc|desc]`.
- Commands:
  - `view ls <col-ref>`
  - `view add <col-ref> <name> [--type table|board|gallery|list] [--group-by <prop>] [--match and|or] [--filter ...] [--sort ...] [--visible-props p1,p2]`
  - `view update <col-ref> <view-ref> [--name ...] [--type ...] [--group-by <prop>|--clear-group-by] [--match and|or] [--filter ...|--clear-filters] [--sort ...|--clear-sorts] [--visible-props ...|--clear-visible-props]`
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

- Board ops: `ls [--include-embedded] [--include-deleted] [--hidden | --exclude-hidden]`, `new <title> [--folder <ref>] [--pin] [--hidden] [--embedded]`, `show <ref>`, `rename <ref> <new-title>`, `mv <ref> (--folder <ref> | --root)`, `pin <ref>`, `unpin <ref>`, `hide <ref>`, `unhide <ref>`, `svg <ref> [--out <file.svg>]`, `clear <ref>`, `attach <board-ref> <note-ref> [--x N] [--y N] [--mode compact|expanded]`, `detach <board-ref> <note-ref>`, `rm <ref> [--permanent]`, `restore <ref>`.
- Element ops (`mote board element`):
  - `ls <board-ref>`
  - `add <board-ref> --type <rect|ellipse|diamond|frame|sticky|text|line|arrow|pen|noteCard> [--text ...] [--title ...] [--label ...] [--x N] [--y N] [--w N] [--h N] [--fill ...] [--stroke ...] [--stroke-width N] [--stroke-style solid|dashed] [--tone sun|mint|sky|rose|sand] [--note <note-ref>] [--mode compact|expanded] [--routing straight|curved]`
  - `update <board-ref> <elem-ref> [...] [--z-index N]`
  - `connect <board-ref> <from-elem> <to-elem> [--type arrow|line] [--label ...] [--from-anchor top|right|bottom|left|center] [--to-anchor ...] [--routing straight|curved] [--style solid|dashed] [--color ...] [--stroke-width N] [--start-arrowhead none|arrow] [--end-arrowhead none|arrow]`
  - `rm <board-ref> <elem-ref>`

## Comments (`mote comment`)

- `ls <note-ref> [--status open|resolved|all]`
- `show <thread-ref>`
- `add <note-ref> <text...> [--quote "<exact-snippet>"] [--block <block-id>] [--scope page|inline|block] [--author "<name>"]`
- `reply <thread-ref> <text...> [--author "<name>"]`
- `edit <msg-ref> <text...>`
- `resolve <thread-ref> [--actor "<name>"]` / `reopen <thread-ref> [--actor "<name>"]`
- `rm <thread-or-msg-ref>`

## Sync Folder (`mote sync`)

Local SQLite (`mote.db`) and local assets always stay plaintext on local disk (`~/.mote` by default), so all `mote` CLI and `mote mcp` commands read and write plaintext seamlessly. All OpLog chunks (`.moteop`), snapshots (`.motesnap`), and attachments (`.moteblob`) written to the Sync Folder are end-to-end encrypted with `XChaCha20-Poly1305` (wrapped via `Argon2id` passphrase + `MOTE-XXXX-…` recovery key; unwrapped machine key cached locally at `~/.mote/keys/<vault_id>.key`).

- `mote sync status [--json]` — show sync state (`idle`/`locked`/`syncing`/`error`), encryption & lock status, Sync Folder path, local DB path, device/vault IDs, last sync time, and pending ops.
- `mote sync [now] [--json]` — trigger an immediate encrypted Push + Pull + Blob sync pass.
- `mote sync set <folder> [--passphrase <pw> | --recovery-key <rk> | --passphrase-stdin] [--json]` — initialize a new encrypted Sync Folder (min 8-char passphrase; returns one-time `recovery_key`) or unlock/connect an existing encrypted Sync Folder (also honors `MOTE_SYNC_PASSPHRASE`).
- `mote sync unlock [--passphrase <pw> | --recovery-key <rk> | --passphrase-stdin] [--json]` — unlock a locked Sync Folder on this machine and immediately flush queued local edits.
- `mote sync lock [--json]` — clear this machine's cached vault key and pause remote Push/Pull while keeping local CLI/MCP plaintext editing and outbox queueing active.
- `mote sync passwd (--passphrase <new_pw> | --passphrase-stdin) [--rotate-recovery] [--json]` — rotate the sync passphrase in `manifest.json` in `O(1)` without re-uploading chunks or blobs (never reads `MOTE_SYNC_PASSPHRASE`).
- `mote sync off [--json]` — disconnect folder sync and return to local-only mode without deleting any local notes or encrypted sync files.

## MCP Server (`mote mcp`)

Run via stdio (`mote mcp [--direct] [--data <dir>] [--server <url>]`) or HTTP (`POST http://127.0.0.1:5230/mcp`).

- **Notes & Folders**: `search_notes`, `list_notes`, `get_note`, `get_backlinks`, `create_note`, `append_note`, `update_note_meta`, `delete_note`, `list_folders`, `create_folder`, `update_folder`, `delete_folder`, `restore_folder`, `list_tags`.
- **Blocks & History**: `list_note_blocks`, `get_note_block`, `insert_note_blocks`, `update_note_block`, `convert_note_block`, `move_note_block`, `delete_note_block`, `list_note_revisions`, `get_note_revision`, `restore_note_revision`.
- **Collections & Templates**: `list_collections`, `get_collection`, `create_collection` (supports inline `properties` & `views`), `update_collection`, `delete_collection`, `restore_collection`, `create_collection_property`, `update_collection_property`, `delete_collection_property`, `create_collection_view`, `update_collection_view`, `duplicate_collection_view`, `reorder_collection_views`, `delete_collection_view`, `list_collection_records`, `create_collection_record`, `upsert_collection_records` (batch idempotent upsert by title or `match_property`), `update_collection_record`, `delete_collection_record`, `collection_template_list`, `collection_template_get`, `collection_template_create`, `collection_template_update`, `collection_template_duplicate`, `collection_template_set_default`, `collection_template_delete`, `collection_template_instantiate`, `list_templates`, `get_template`, `create_template`, `update_template`, `delete_template`, `create_note_from_template`.
- **Rich Markdown Authoring**: Native Callouts via `> [!INFO|TIP|WARNING|NOTE]` or `> 💡 ...` / `> ⚠️ ...`; native Toggles via `<details><summary>Title</summary>...</details>` (single- or multi-line), `>+ Summary`, `># Heading`, or `::: toggle`. Always attach tags via the top-level `tags` array (`--tag` in CLI); `#tokens` in Markdown bodies stay literal and are not auto-extracted.
- **Whiteboards**: `list_whiteboards`, `get_whiteboard`, `create_whiteboard`, `update_whiteboard`, `delete_whiteboard`, `restore_whiteboard`, `attach_note_to_whiteboard`, `detach_note_from_whiteboard`, `list_whiteboard_elements`, `add_whiteboard_element`, `update_whiteboard_element`, `connect_whiteboard_elements`, `delete_whiteboard_element`, `clear_whiteboard_elements`.
- **Comments & Demo**: `list_comments`, `get_comment_thread`, `create_comment`, `reply_comment`, `edit_comment`, `resolve_comment`, `delete_comment`, `seed_demo_workspace`.
- **Visibility & Hidden Space**: All read/list/search tools (`list_notes`, `search_notes`, `get_backlinks`, `list_folders`, `list_tags`, `list_whiteboards`, `list_collections`) accept optional `hidden?: "all" | "only" | "exclude"` (default `"all"`, preserving full normal access) and return `hidden_at`, `hidden`, and `effective_hidden` (reflecting folder/collection inheritance). Create/update tools (`create_note`, `update_note_meta`, `create_folder`, `update_folder`, `create_whiteboard`, `update_whiteboard`, `create_collection`, `update_collection`, `create_collection_record`, `update_collection_record`) accept optional `hidden?: boolean`.
- **Resources**: `mote://notes/recent`, `mote://notes/{id}`, `mote://folders`, `mote://tags`, `mote://collections`, `mote://collections/{id}`, `mote://whiteboards`, `mote://whiteboards/{id}`.
