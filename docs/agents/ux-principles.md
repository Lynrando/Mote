# Desktop UX Principles

Apply every principle below when designing, implementing, or reviewing any Mote desktop UI, interaction, window, overlay, shortcut, or empty state.

## 1. Show directly instead of explaining with text

- Represent visual choices visually: use miniature preview thumbnails for appearance/layout options, visual stroke-width bars and swatches for styling controls, and interactive pickers (e.g., calendar date picker, `@Today`/`@Now` mention chips with live resolved preview) instead of raw syntax strings (`YYYY-MM-DD`, `{{date}}`).
- Let live UI state carry meaning instead of writing helper paragraphs. Keep placeholders concise and omit developer/CLI jargon (`--data`, `CLI and MCP`, flag names) from desktop chrome and onboarding copy.
- Display real data only; leave unset fields blank or neutral rather than fabricating placeholder status pills.

## 2. Finish in one step instead of two

- Support direct manipulation in place: inline rename, single-click entry into editing (e.g., clicking an empty canvas or `/image` placeholder), clickable table headers for sorting, and in-place Side-Peek for embedded Collection records instead of ejecting the user from their current note.
- Keep high-frequency creation and navigation reachable even when the sidebar is collapsed, and give Settings/modal views an obvious Back/Close return path.
- Apply preference and hotkey changes immediately on interaction with zero separate "Save" / "Apply" ceremony.

## 3. Prefer Undo over confirmation; guard truly irreversible actions

- Execute reversible deletions and structural changes immediately and offer a one-click `ToastUndo` (covering Notes, Canvases, Folders, Collections, Collection Properties/Views/Templates, Comments, and Version History restores).
- Surface every soft-deleted workspace entity (Notes, Canvases, Folders, and Collections) in Settings → Trash for recovery.
- For genuinely irreversible actions (e.g., emptying Trash, permanently deleting items, discarding unsaved edits to an external disk file), show an explicit prompt and never bind bare `Enter` to the destructive button.

## 4. Preserve spatial continuity with zero layout jitter

- Reserve layout geometry up front for hover-revealed controls (row/column handles, card `⋯` menus, active tab chevrons, hover borders, inline action buttons) so hovering produces `0pt` reflow.
- Reserve scrollbar gutters (`scrollbar-gutter: stable`) and keep identical container widths, padding, and topbar geometry across every tab, filter, and route switch (e.g., Settings Appearance ↔ Sync & Data ↔ Shortcuts ↔ Trash, Home All ↔ Favorites, Inbox Active ↔ Stale, Hidden filters, Collection views) so switching views produces **0px horizontal or vertical layout jump**. Never let a scrollbar appearing/disappearing or an unstyled `Suspense` fallback jolt the layout.
- Pair instant initial launch with a silky asymptotic settle tail (`cubic-bezier(0.16, 1, 0.3, 1)` over `220ms–340ms` — reaches ~85% travel within the first ~65ms so pointer interactions feel locked to the cursor, then glides smoothly to rest with zero abrupt brake; animate GPU-composited `transform`/`opacity`/`border-color` only and never multi-layer `box-shadow` repaints).
- Keep parent drawers and reference panels open when interacting with child overlays or the referenced document: clicking any `BlockEditor` overlay inside Side-Peek must not close Side-Peek, and clicking/selecting inside the document must not dismiss Version History or Comments Drawer.
- Offset floating overlays cleanly below the topbar (`HeaderH`), clamp submenus inside viewport bounds, and scroll keyboard-selected items into view.

## 5. Keep surfaces calm and eliminate duplicate controls

- Reveal secondary block chrome subtly on hover/focus instead of competing with prose (hide empty image captions and non-essential block controls at rest).
- Place each action once per surface context: avoid repeating adjacent topbar buttons inside the `⋯` menu, duplicating footer hints on both sides, or mirroring the same controls across a card header, overflow menu, and selection bar simultaneously.
- Reserve native macOS traffic lights for window closing; omit redundant custom `×` buttons on native frameless windows.

## 6. Give honest feedback and leave zero dead ends

- Surface real errors (`ToastError` or inline error banner) whenever a load, save, import, or upload fails; never clear `dirty` before persistence succeeds and never claim a setting is saved unless it genuinely persists.
- Confirm silent clipboard/save actions (e.g., `"Link copied"`) with a single clear feedback indicator rather than two simultaneous indicators or silence.
- Give every empty state and placeholder a direct next action (e.g., `/image` opens a file picker or offers a clickable upload button; attachment cards open/reveal/download; empty Collections offer `+ New`).

## 7. Keep one muscle memory across every window and control

- **One icon, one meaning**: `star` = Favorites, `pin` = Pin to desktop (always-on-top floating window), `layers` = Collection, `template` (`files`) = Templates, `search` = consistent global vs in-page scope. Never use the `sparkles` icon anywhere in Mote.
- **Modal shortcut scoping (`mygo/ui`)**: register keyboard navigation (`↑`/`↓`, `Enter`, `Esc`, toggle shortcuts) *inside* the active `.Modal()` scope, and consume `Esc` only when the current layer actually handles it so nested surfaces (Canvas, inline editors, menus) receive `Esc` first.
- **Consistent key semantics**:
  - `Esc` cancels/reverts inline edits, dismisses the topmost overlay/menu/batch-select mode, and never commits edits unexpectedly.
  - `Enter` selects the highlighted filtered item (never creates a partial-query garbage option when a match exists, and never silently links an unhighlighted row on empty input).
  - `⌘S` saves across all editable windows (Main editable views, Quick Note alongside `⌘↵`, Pinned Note, External `.md`) and stays silent on non-editable routes.
  - `⌘N` matches its label (`"New Note"` creates a note).

## Pre-merge UX check

Before finishing any UI change, verify every modified surface against all seven principles above—especially keyboard scoping inside modals, `0pt` hover stability, Undo/Trash coverage, honest error handling, and 2× Retina visual inspection in both Light and Dark themes.
