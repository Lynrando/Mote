---
name: mote-agent-memory
description: Recall, record, verify, deduplicate, supersede, and sync cross-agent long-term memories stored in Mote's unified Memory Collection. Use at the start of non-trivial tasks to recall user preferences/project facts, whenever the user corrects you or states a durable preference/decision, or when unifying memories from Claude Code, Cursor, Codex, and Antigravity.
---

# Mote Unified Agent Memory Skill

Mote's **Memory** System Collection is the single local-first, E2EE-synced memory hub shared across all AI coding agents (Claude Code, Cursor, Codex, Antigravity, OpenCode, and manual notes).

## 1. Recall Before Acting

At the start of non-trivial work — especially when entering a repo, making architectural choices, or writing UI/code matching user taste — query relevant memories:

```bash
mote memory recall "<topic or task>" --project "<repo-or-project>" --limit 10 --json
```

(Or call MCP tool `recall_memories` with `query`, `project`, and `limit` — supports both English and Chinese/CJK natural-language hybrid recall.)

## 2. When to Record a Memory

Save a memory ONLY when it has durable cross-session value:
- **Preference**: Coding style, package manager, tone, UI/UX taste, language preference.
- **Decision**: Architectural choice, ADR rationale, chosen trade-off and why.
- **Project**: Repo layout, build/test commands, deployment constraints, domain invariants.
- **Workflow**: Recurring release/review/testing habits requested by the user.
- **Rule**: Hard guardrails or user corrections ("never do X", "always verify Y").
- **Fact / Person**: Stable team roles, service owners, key environment facts.

**Never store**:
- Secrets, API keys, passwords, bearer tokens, or private credentials.
- Ephemeral task progress, temporary TODOs, or trivia easily derived from `git log` / files.

## 3. Deduplicate & Supersede (Never Accumulate Contradictions)

Before creating a new memory, **always recall first** (`mote memory recall` / `recall_memories`):
1. If an identical memory already exists and is still accurate → call `mote memory verify <id>` (`verify_memory`) to refresh `Last Verified` rather than duplicating it.
2. If an older memory is now outdated or contradicted by a new user correction → call:
   ```bash
   mote memory supersede <old-id> --title "<new concise takeaway>" --kind Rule --scope Project --project "<repo>" --agent "<your-agent>" --file - --json <<'EOF'
   Context, rationale, and [[related note]] links.
   EOF
   ```
   (Or MCP `supersede_memory`.) This marks the old entry `Superseded` and cross-links the replacement cleanly.
3. Otherwise save via:
   ```bash
   mote memory add "<concise one-line memory>" --kind Preference --scope Global --agent claude --pin --json
   ```
   (Or MCP `remember`.) Matching active memories across agents are automatically deduplicated and refreshed in place (`deduplicated: true`, preserving wikilinks, pinned status, and merged tags); pass `--force-new` / `force_new: true` only when you intentionally want a distinct entry. Reserve `--pin` for high-signal core preferences/rules that should always load at session start.

## 4. Unifying External Agent Memories

- **Pull scattered memories from disk into Mote** (idempotent, deduplicated by `External Ref`):
  ```bash
  mote memory import --from all --json    # supports: claude, cursor, codex, agy, all
  ```
- **Sync pinned core memories out to static agent instruction files** (writes strictly inside `<!-- mote:memory:start --> ... <!-- mote:memory:end -->` without touching user rules outside the fence):
  ```bash
  mote memory sync --target claude,codex,cursor,agy --json
  ```
