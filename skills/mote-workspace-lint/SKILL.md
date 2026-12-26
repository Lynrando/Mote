---
name: mote-workspace-lint
description: Audit and repair Mote knowledge base hygiene — broken wikilinks, unlinked mentions, orphan notes, untitled/empty drafts, duplicate titles, tag drift, heading structure, stale Inbox items, and outdated Memories. Use when asked to lint, audit, clean up, or check health of the workspace.
---

# Mote Workspace Lint Skill

Keep the user's Mote vault interconnected, clean, and structurally healthy using Mote's native deterministic lint engine before making targeted repairs.

## 1. Run Deterministic Diagnostics First

Never read hundreds of notes linearly when Mote can scan SQLite in milliseconds:

```bash
mote lint --scope all --json
```

(Or call MCP tool `get_workspace_overview` with `action: "lint"`, `scope: "all"`.)

Supported scopes: `all`, `links`, `structure`, `hygiene`, `inbox`, `memory`.

## 2. Diagnostic Categories & Severity Triage

Group findings cleanly for the user:

1. **Errors (Fix First)**:
   - `broken_link` — `[[wikilink]]` referencing a missing or deleted note.
   - `broken_asset` — `mote-asset://<sha256>` referencing a missing blob.
2. **Warnings (High Value)**:
   - `unlinked_mention` — active prose mentioning another note's title without `[[wikilink]]`.
   - `duplicate_title` — multiple active notes with identical normalized titles.
   - `tag_drift` — tags differing only by casing, punctuation, or obvious synonymy.
   - `expiring_inbox` — `stale` Inbox items approaching auto-trash deadline.
   - `stale_memory` — `Active` Memory records unverified for >90 days or `Needs Review`.
3. **Suggestions (Optional Hygiene)**:
   - `orphan_note` — zero backlinks, zero outlinks, and zero tags.
   - `empty_or_untitled` — blank title or tiny stub body outside Inbox.
   - `heading_jump` — skipped heading levels (e.g. H1 directly to H4).
   - `open_comment_old` — unresolved comment threads older than 14 days.

## 3. Safe Repair Protocol

- **Safe automatic fixes** (explicitly confirmed or requested via `--fix`):
  - Run `mote lint --fix --dry-run --json` first to preview deterministic repairs (`unlinked_mention` linking, tag case normalization).
  - Apply via `mote lint --fix --json` or MCP `manage_workspace(action="apply_lint_fixes")`.
- **Semantic fixes (always confirm before mutating)**:
  - Merging duplicate notes, retargeting broken `[[wikilinks]]`, renaming untitled drafts, or archiving/superseding outdated memories.
  - Use surgical block operations (`mote block update` / `edit_blocks(action="update", ...)`) so callouts, tables, HTML blocks, and revision history remain intact.
- **Guardrails**:
  - Never permanently delete (`--permanent`) any note, folder, collection, or memory during lint.
  - Optionally save a concise `Lint Report — YYYY-MM-DD` summary note with `mote://note/<id>` links if the user asks for an audit log.
