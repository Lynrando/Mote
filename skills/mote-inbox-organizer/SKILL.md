---
name: mote-inbox-organizer
description: Organize and triage quick notes and memos in Mote's Inbox into structured Notes, Folders, Collections, or Agent Memory before they go stale or auto-trash. Use when asked to organize Inbox, process quick notes, clear stale memos, or file captured ideas.
---

# Mote Inbox Organizer Skill

Turn fast, zero-friction captures in Mote's **Inbox** into clean, linked, long-term knowledge — using the user's real workspace taxonomy rather than inventing arbitrary folders.

## 1. Survey Before Touching Anything

Always inspect both the Inbox queue and the existing workspace map first:

```bash
mote inbox ls --state active,stale --json
mote folder ls --json
mote collection ls --json
mote tags ls --json
```

(When MCP tools are connected, call `manage_inbox(action="list")`, `get_workspace_overview(action="folders"|"tags")`, and `manage_collections(action="list")`.)

## 2. Classification & Clustering Rules

For every memo in `active` or `stale` state:
1. **Search for existing homes**: Run `mote search "<key phrase>" --hybrid --json` (or MCP `search_notes` with `mode: "hybrid"`). If an existing note clearly covers the same topic, prefer **appending/merging** into that note rather than creating near-duplicate fragments.
2. **Cluster related memos**: Group multiple short captures about the same project/meeting/idea so they graduate into one crisp note instead of scattered stubs.
3. **Choose the right destination**:
   - **Move to Folder**: Standalone note worth keeping → assign a clear descriptive title, attach 1–3 existing `#tags`, link related notes with `[[wikilinks]]`, and move out of Inbox (`mote inbox move <id> --folder "<path>"` or MCP `manage_inbox(action="move", ...)`). Moving out of Inbox automatically clears its expiration timer.
   - **Merge into Existing Note**: Append cleanly with `mote block append <target> --file -` (or MCP `edit_note(action="append", ...)`, preserving revision history), then soft-delete the source memo.
   - **Convert to Collection Record**: Actionable task, roadmap item, or tracked entry → create a row in the matching Collection (`mote collection row add` / `manage_collections(action="create_record", ...)`) with populated properties.
   - **Promote to Memory**: Durable user preference, architectural decision, rule, or recurring workflow → save into the `Memory` Collection via `mote memory add` (or MCP `manage_inbox(action="promote_memory", ...)` / `manage_memory(action="remember", ...)`), then archive/soft-delete the raw memo.
   - **Snooze / Keep**: Still incubating and needs more time → `mote inbox snooze <id> --days 7` (or star it if `exempt_favorites` is enabled).
   - **Trash**: Obvious scratchpad noise or obsolete reminders → soft-delete ONLY (`mote rm <id>` / `edit_note(action="delete", ...)`). **Never pass `--permanent`** without explicit user approval.

## 3. Execution Protocol

1. **Propose first for large batches**: When triaging more than 3 memos (or merging/trashing anything non-trivial), present a concise Markdown plan table (`Memo | Age/State | Proposed Action | Target`) and confirm before mutating, unless the user explicitly asked for autonomous execution.
2. **Preserve original meaning**: Never drop concrete numbers, URLs, quotes, or checklist items when cleaning up prose.
3. **Report with deep links**: Conclude with a concise summary referencing every graduated or updated item via `mote://note/<id>` or `mote://collection/<id>` links so the user can jump straight to any change.
