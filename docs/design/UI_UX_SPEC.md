# Mote UI/UX Design Specification

> Authoritative design system and interaction specification for Mote. All future UI/UX work in `internal/theme`, `internal/design`, and `internal/quietui/*` must conform to this document.

---

## 1. Visual Identity & Dual Surface Presets

Mote provides **two surface presets** built on **one unified semantic Design Token system**, each supporting **Light** and **Dark** modes with verified contrast:

### 1.1 Apple Glass (Default — `surface_material: "glass"`)
Inspired by macOS Tahoe frosted glass:
- **Window & Backdrop**: Calm low-saturation misty ambient backdrop (light `#e6eaf2` / dark `#10141e`), translucent native vibrancy when available.
- **Sidebar & Canvas**: Frosted glass sidebar island separated cleanly from the primary writing plane; 1px top specular rim (`ColorSurfaceRim`) and soft elevation.
- **Floating Chrome**: Pill-shaped glass capsules (`Toolbar`, `Topbar` controls, `Batch Bar`) with crisp concentric inner buttons.
- **Brand Accent**: System Blue (`#007aff` light / `#409cff` dark) with soft tint (`rgba(0,122,255,0.11)` light / `rgba(64,156,255,0.20)` dark).

### 1.2 Crafted Minimal (`surface_material: "minimal"`)
Inspired by Things 3, Linear, and Quiet.md:
- **Sidebar & Paper**: Warm off-white sidebar (`#f7f7f5` light / `#141416` dark) paired with pure paper canvas (`#ffffff` light / `#19191b` dark) separated by a `0.5px` hairline rule.
- **Cards & Popovers**: Clean opaque cards (`#ffffff` / `#1f1f22`) with subtle resting elevation and restrained neutral hover rings.
- **Brand Accent**: High-contrast neutral ink (`#18181b` light / `#f1f1f3` dark) with soft tint and blue link accent (`#2563eb` / `#60a5fa`).

---

## 2. Core Geometric & Interaction Laws

### 2.1 Concentric Radius Law (Global Invariant)
Every nested interactive control inside a padded container **must** satisfy:

$$R_{\text{inner}} = \max(4\text{pt},\; R_{\text{outer}} - \text{Padding})$$

Implemented via `design.InnerRadius(outer, pad)`:
- **Popovers & Menus**: Outer `14pt` (Glass) / `12pt` (Minimal), `4pt` padding → inner rows `10pt` / `8pt`.
- **Floating Format Bar / Toolbars**: Outer `14pt` (Glass) / `12pt` (Minimal), `4pt` padding → inner buttons/toggles `10pt` / `8pt`.
- **Segmented Controls**: Outer `12pt`, `3pt` padding → inner segment `9pt`.
- **Cards**: `16pt` (Glass) / `12pt` (Minimal).

### 2.2 Icon-Button-First Rule
Whenever an icon + tooltip communicates an action unambiguously (`Select`, `Filter`, `Properties`, `Grid/List`, `Preview`, `Edit`, `Expand/Collapse`, `Duplicate`, `Delete`, `Close`), render a clean uniform icon button rather than a text button.

### 2.3 State Continuity Law
Transitions between states (expanded ↔ collapsed, resting ↔ hover, unselected ↔ selected) must preserve anchor position and container geometry:
- Never shrink a full-width card into a narrow centered pill when collapsing (e.g., `References` drawer keeps 100% width and `40pt` header height in both states).
- Never let hover metadata overlap content text (e.g., Home card `Edited` timestamp sits in a reserved non-overlapping footer strip).
- Never paint opaque solid white fills (`#ffffff`) over translucent sidebar washes (`OnWash` buttons use translucent wash hover/active tokens).

### 2.4 No Import / Export UI
Mote intentionally omits Import and Export menu items and views from the application UI to keep chrome minimal and focused.

---

## 3. Information Architecture — Unified Workspace Tree (Option A)

Mote uses a **single unified workspace tree** (Quiet.md / Notion mental model) rather than splitting `Collections` and `Documents` into separate sidebar sections:

- **Top**: `Home`
- **Main Tree (`Workspace`)**: Notes, Whiteboards (Canvases), and Collections are **equal first-class items**. Any of them may live at workspace root or inside any `Folder` (e.g., `Work` can contain `Roadmap` Collection alongside `Weekly Product Sync` and `Design System Notes`).
- **24pt Right-Rail Alignment & Hover Reveal**:
  - `Workspace` section actions (`Filter` + unified `+`) hide at rest (staying visible while a filter or menu is open) and align pixel-for-pixel with trailing counts and row `⋯` buttons inside a fixed `24pt` right rail.
  - Hovering a tree row swaps its count to `⋯` in the exact same `24pt` slot (zero layout shift).
- **Unified `+` Menu**: `New Note`, `New Canvas`, `New Collection`, `New Folder`.
- **Unified Filter**: `All items`, `Notes only`, `Canvases only`, `Collections only`, `Favorites`. Empty folders auto-hide when filtering and folder counts reflect filtered matches; sidebar filter is completely decoupled from Home sort mode.
- **Breadcrumbs**: Reflect real folder paths (e.g., `Work / Roadmap`, `Work / Roadmap / <Record Title>`, or root `Reading`).

---

## 4. Home Gallery (Quiet.md-Calibrated)

- **Topbar**: Minimal — `Home` title + centered `Search… ⌘K` trigger. No redundant `...` or `+` buttons.
- **Grid**: Calm 4-column desktop layout (`gap: 20pt`) with `5:6` cards rendering true miniature multi-block page previews.
- **Distinct Asset Signatures**:
  1. **Folder**: Frosted pocket + top tab ear + fanned inner sheets lifting on hover.
  2. **Collection**: Stacked layered ledger card (offset top back-card + header bar + miniature table rows with semantic status dots).
  3. **Whiteboard / Canvas**: Studio artboard card with corner crop ticks and crisp vector preview.
  4. **Note**: Miniature editorial paper with real multi-block typography/media.
- **360° Hover Integrity**: Inner bottom fade clips cleanly inside the card's rounded corners and ends strictly above the reserved metadata footer strip; hover ring/shadow is uninterrupted around all four corners.

---

## 5. Document Editor & Embedded Media (Notion-Calibrated)

- **Measure & Rhythm**: `740pt` centered reading measure; `+` and `⋮⋮` handles hang in the left margin without reducing content width. `15pt` body text, `~1.72` line-height, `6pt` sibling todo/list gap, `14pt` paragraph gap, `20pt` visual block gap (images, whiteboards, callouts, code, embedded collections).
- **Keyboard Editing**: Full Notion-grade `Backspace`/`Delete` block deletion & merge, empty container unwrap, selected non-text block deletion with `Undo` toast, and cross-block `↑`/`↓` navigation.
- **Todo Strikethrough**: Vertically centered across CJK and Latin glyphs.
- **Floating Format Bar**: Concentric capsule/bar containing Bold, Italic, Underline, Strike, Inline Code, and Notion-style **`A ▾` Text Color & Background Highlight Picker**.
- **Block Menu & Lossless `Turn into`**: Single clean `⋮⋮` handle (no double-chevron clash, no AI sparkles icon); `Turn into ›` opens a clean submenu with type icons and active check; converting preserves nested children and block content losslessly.
- **Seamless Embedded Whiteboard**: Transparent background matching document paper (NO dot grid, NO redundant headers/hints, NO `Expand` height toggle), auto-fit full-scene overview (never cropped), hover-only icon bar (`Preview` floating lightbox + `Edit` fullscreen modal with dot grid).
- **Seamless Collapsible References**: No `?` or `×` icons; fixed `40pt` header with `Backlinks` / `Outgoing` tabs and rotating chevron; identical 100% width when expanded or collapsed.

---

## 6. Multi-Collection Lifecycle

- **Create Collection Dialog**: Triggered from Sidebar `+ → New Collection` or `⌘K`. Fields: Name, Location (`Workspace root` or any Folder), Starting Schema (`Blank` / `Tasks` / `Reading` / `Tracker`), and toggle `Include note body (Content)`.
- **System + Custom Properties**:
  - System: `Title` (locked), `Content` (toggleable note body), `Edited`, `Created`.
  - Custom: `Text`, `Select` (color options), `Number`, `Date`, `Checkbox`, `URL`.
- **Visual New & Edit Property Flow (No cramped native `<select>`)**:
  - Properties toolbar icon shows visibility list + `+ New property`; table rightmost `+` header & Side-Peek `+ Add property` jump straight to **New Property**; clicking any table column header opens **Edit Property**.
  - 2×3 visual icon type grid; selecting `Select` reveals live option pills (click dot to cycle semantic color, `×` to remove, inline `Add option…`).
- **Single Record Creation Entry**: Toolbar `+ New` is the canonical creation button (no duplicate bottom `+ New item` row in Table view). Clicking `+ New` creates a record inheriting active filters and opens Side-Peek focused on Title.
- **Identical Record Content (`Side-Peek ↔ Full Page`)**:
  - When `Content` is enabled, Collection records mount the **exact same Block Editor engine** as standalone Documents (margin handles, Slash insert, Turn into, Format Bar, centered Todo strikethrough, seamless Canvas, collapsible References).
  - Expanding `⤢` opens the exact same live record full-page with its Properties table above the identical block body.
- **Schema-Agnostic Batch Action Bar**: Leftmost table checkboxes select rows only → bottom pill bar displays `N selected` + **`Edit property`** (2-step dynamic picker listing the active Collection's real custom properties, never hardcoded status values) + `Duplicate` icon + `Delete` icon (`Undo` toast) + `×` clear.
- **Dynamic Multi-Views & Embeds**: Starts with 1 `Table` view; `+` dynamically adds `Table` / `Board` (groupable by any `Select` property with column `+` quick-add) / `Gallery`; generic 2-step property Filter; real embedded dynamic Collection Views inside any Document.
