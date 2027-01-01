# iamhero Design Language

How to design new pages, panels, and widgets that belong to `iamhero`.

This document defines the **generative grammar** — the spirit, visual channels, proportions, and composition rules. For implementation regressions, htmx traps, WCAG hit-area rules, and the pre-deploy checklist, see `.claude/skills/ui-review/SKILL.md`. Approved visual references live in `docs/mockups/terminal.html`, `docs/mockups/task-sheet.html`, `docs/mockups/task-report.html`, `docs/mockups/micro-animations.html`, `docs/mockups/task-scenarios.html` (approved 2026-12-01, HERO-239), `docs/mockups/buttons.html` (the button reference, HERO-240) and `docs/mockups/wordmark.html` (brand wordmark, approved 2026-12-01); production tokens live in `internal/apps/assets/css/terminal.css`.

---

## 1. Metaphor & Physics

`iamhero` is **an engineering drafting sheet in light mode and a control-room console in dark mode** — dense, calm, keyboard-first, and legible at a glance. It is neither a soft rounded SaaS dashboard nor a glowing retro-hacker terminal.

- **Two materials, one instrument:**
  - **Light theme (`html:not(.dark)`):** squared paper background (`--t-paper: #f2efe6`, `12×12px` grid), side columns on tinted card stock (`--t-panel-side: #e9e5d9`), centre work column on a bright white sheet (`--t-panel-main: #fffdf7`), dark ink (`--t-ink: #141414`, `--t-dim: #5f5d56`, `--t-line: #cfcabb`), orange `#e8730c`, cyan `#128ea3` (text `#0b6f80`), selection `#ffe6cf`, and highlighter-pen tags.
  - **Dark theme (default):** control-room black (`--t-paper: #0b0b0b`), matte dark panels (`--t-panel: #0f0f0f`, `--t-line: #2b2a27`), orange `#f08a24`, cyan `#4fd1e0`, selection `#1f1408`. Focus is created by **ink brightness** rather than surface tint — the centre holds full `--t-ink` (`#e9e7e1`), while **both** side columns (left nav and right sheet) step back to `--t-side` (`#9a978d`).
- **Zero softness:** `border-radius: 0` on every container, button, input, chip, and tab. No background gradients, no glass/blur, and no elevation drop shadows on grid panels.
  - *Only two exceptions:* circular live/status dots (`.t-dot`, `.t-fresh i` — round = pulse/state, rectangular = structure) and floating overlays above the document plane (`.t-dialog`, `.t-hl-pop`).
- **Depth without shadows:** Hierarchy comes from three things only:
  1. `1px` structural hairlines (`--t-line`),
  2. surface / ink contrast between centre and sides (`--t-panel-main` vs `--t-panel-side`, `--t-ink` vs `--t-side`),
  3. **inversion** (`--t-ink` background with `--t-paper` text).
- **Signature frame:** Every `.t-panel` carries `1px solid var(--t-line)` plus four **1px-thick, 7px-long corner ticks** painted via CSS `background-image` gradients (`--tk` = tick colour, `--ts` = tick length, no extra wrapper divs). Panel headers (`.t-h`) stay transparent over the panel surface (no tinted header bars).

---

## 2. Spatial Architecture

Every page is organised by **distance from the user's current work**:

- **Top rail (`.t-top`, `40px` desktop):** Plain typographic brand wordmark (`i am › HERO`, Prompt Glyph via `components.Brand` — `i am` in `--t-dim`, orange `›`, `HERO` bold `--t-ink`; large landing surfaces use `components.BrandStamp` Stacked Drafting Stamp; reference `docs/mockups/wordmark.html`) · single global capture input (`INBOX ›`, `max-width: 560px`) · compact right-aligned system telemetry (sync time, service health chips, theme/scope).
- **Left column (`.t-side`, `210px`):** Navigation, views, contexts, projects, perspectives. Always secondary in surface/ink weight.
- **Centre column (`.t-main`):** **The object itself** — the list you are triaging or the task/resource you are acting on. Cap readable width on detail views (`max-width: 880px` on task pages, `max-w-5xl` on sparse action lists) so short rows do not stretch buttons to the far edge of ultrawide monitors.
- **Right column (`.t-sheet` / `.t-split-side`, `360px+`, sticky):** **Everything *about* the object, not the object itself** — schedule, activity log, agent telemetry, assistant chat, or list item peek. Split into full-width tabs (`.t-stabs`) instead of stacking endless cards below the main content.
- **Bottom rail (`.t-status`, `26px`, desktop only):** Keyboard legend (`<kbd class="t-kbd">`) on the left, backend/sync health on the right. Hidden on phones (no hardware keyboard).
- **Panel spacing:** Stacked `.t-panel` elements never touch and never nest inside one another. Separate sibling panels by `12px` (one grid square). Inside a single panel, subdivide with `.t-h` headers and `1px` dividers instead of nesting boxes.

---

## 3. Semantic Channel Contract

90% of the viewport stays neutral ink on paper/black so that **every coloured pixel carries an unambiguous meaning**. When designing a new feature, map its domain concepts to these existing channels — never invent a new colour role.

| Visual channel | Reserved meaning | Tokens / classes |
|---|---|---|
| **Inversion** (ink fill, paper text) | Active navigation/tab, primary entity key, primary CTA, keyboard keycap | `.t-inv`, `.t-btn-pri`, `.t-stab-on`, `.t-kbd`, `[aria-current="page"]` |
| **Orange** (single brand accent) | Entry point, focus, current cursor/selection, section anchor, in-progress, flag, today | `--t-orange`, `.t-h::before` (`3×14px`), `.t-fill`, `.t-cur`, `--t-sel`, `⚑`; `--t-orange-text` for text and glyphs |
| **Cyan + `◆`** | Anything authored or operated by an **AI agent**, plus external/reference links | `--t-cyan` (3px borders, dots), `--t-cyan-text` (accessible text/links), `.t-agent`, `.t-rep`, `.t-asst-ai` |
| **Filled status chips (`.t-s-*`)** | High-salience state or alert: `red` = error/overdue/miss/blocked, `green` = ok/done/live, `amber` = warning/high priority/review, `ink` = system active/claimed | `.t-s-red`, `.t-s-green`, `.t-s-amber`, `.t-s-ink` |
| **Highlighter chips (`.t-c-*`)** | Soft classification: tags, contexts, types, categories. Low visual noise so they never compete with `.t-s-*` status chips | `.t-c-blue`, `.t-c-yellow`, `.t-c-green`, `.t-c-pink`, `.t-c-violet`, `.t-c-teal`, `.t-c-gray` |
| **Outline chips (`.t-s-out`)** | Secondary meta-actions or neutral badges (`EDIT`, `DELETE`, `COPY`, `RETRY`, `THEME`) | `.t-s-out` |
| **Text-only type mark (`.t-mark`)** | Item kind inside dense list rows — coloured bold text with **no fill**, distinct from tag chips | `.t-mark` |
| **3px left edge (`border-left: 3px`)** | Provenance / stream affiliation on rows, blocks, and cards | `--t-orange` = selected/active form, `--t-ink` = description/quote, `--t-line` = human comment, `--t-cyan` = agent output/report, `--t-amber` = review/stale attention, `--t-green` = resolved reply, `--t-red` = error/failure |
| **Solid vs dashed `1px` divider** | `1px solid var(--t-line)` separates **structural records** (headers, table rows, KV fields); `1px dashed var(--t-line)` separates **chronological stream entries** (activity log, transcript turns, scenario checks) | `.t-table`, `.t-kv` (`solid`) vs `.t-ev`, `.t-tr` (`dashed`) |

Contrast rules:
- Use `--t-dim` for all secondary readable text (including sidebar hotkey digits and event timestamps); `--t-faint` is strictly for decoration, grid hairlines, placeholders, or struck-through completed items — never for text the user needs to read.
- Use `--t-orange-text` (`#a04800` light, 4.6:1 or more on every light surface) for orange text, links, inline code and glyphs; raw `--t-orange` (`#e8730c` light, 2.4 to 3.0:1) is for fills, lines, outlines and the brand `›`. On a surface that is dark in the light theme (inverted ink, a highlighted code block) orange text stays raw `--t-orange`. In templates write `text-[var(--t-orange-text)]`, not `text-primary`.
- Use `--t-red-text` (`#b42a1b` light, 5:1 or more on every light panel) for all red text and glyphs, failure messages first; raw `--t-red` (`#d23b2a` light, 4.15:1 on the page) is for fills, lines and edges.
- Use `--t-cyan-text` (`#0b6f80` light) instead of raw `--t-cyan` for readable cyan text, and `--t-h-yellow-t` (`#7a5a00` light) instead of raw `--t-amber` (`#e0a21b`, ~2.1:1 on paper) for warning text on light panels.
- Filled status chips flip text ink per theme: `--t-red-ink` is `#1a0200` in dark mode (white on `#ff5b4a` fails AA) and `#fff` in light mode; `--t-green-ink` is `#04140a` in dark mode.
- **Inverted-surface contrast:** Inside inverted `--t-ink` blocks (active tabs, active nav rows, `.t-btn-pri`), keep text in `--t-paper` / `currentColor` — never place cyan or amber glyphs on `--t-ink` (in dark mode `--t-ink` is light `#e9e7e1`, making cyan unreadable).

---

## 4. Typography, Glyphs & Data-as-Typography

- **One font family everywhere:** `"JetBrains Mono", ui-monospace, Menlo, monospace` with `font-variant-ligatures: none`. All numbers, timestamps, IDs, counts, and percentages use `font-variant-numeric: tabular-nums` so columns align vertically.
- **Three type scales only:**
  1. **Service labels (`10.5–11.5px`, `UPPERCASE`, `letter-spacing: .06em`):** panel headers (`.t-h`, `11.5px` bold), table headers, KV keys, tabs, buttons, field labels (`10.5–11px`).
  2. **Working fabric (`12.5px`):** 90% of the UI — rows, values, prose, inputs, logs.
  3. **Anchor figures (`15px` bold for object titles; `18–26px` `800` weight for KPI metrics and calendar day numbers):** only when a title or number *is* the primary object.
- **12px vertical rhythm:** Background grid `12px`; panel gap `12px`; nav row `24–26px`; data row / KV row / panel header / tabs `28–32px`; top bar `40px`; status bar `26px`.
- **Typographic glyphs instead of icon packs:** Do not pull in SVG icon libraries when a geometric Unicode glyph communicates clearly:
  - `›` direction / prompt / breadcrumb separator
  - `◆` AI agent identity
  - `⚑` flagged / pinned attention
  - `✦` feature / type marker
  - `✓` done, `◉` verified, `○` remaining / idle, `◐` paused, `●` active, `!` risk/alert
  - `▸` / `▾` native `<details>` disclosure toggle
  - `⛓` blocker / dependency
  - `·` inline metadata separator, `—` empty value
- **Block micro-visualizations instead of charts:** Represent progress, quota, or uptime with pure CSS typographic blocks rather than heavy SVG charts:
  - **Segmented bar (`.t-seg`):** `3×12px` vertical ticks with `2px` gap (`--t-line` empty, `--t-green` or `--t-orange` filled) for progress, quotas, and completion ratios.
  - **Slot strip (`.t-hb`):** equal-width narrow vertical bars (`24` slots, `2px` gap, `14px` tall) for time-series health, heartbeats, delivery history, or rate-limit windows (`--t-green` ok, `--t-amber` slow/warn, `--t-red` miss/fail, `--t-line` idle).

---

## 5. Primitive Composition Guide

Before creating custom CSS, assemble new views from existing `.t-*` building blocks:

- **Panel header (`.t-h`):** Always `3px` orange left bar (`::before`) + uppercase title + optional dim count or `.t-seg` + flex spacer + right-aligned `.t-s-out` actions or `.t-fresh` live dot. On detail pages, the main panel header doubles as the breadcrumb (`HERO › HERO-40 › [HERO-42]`).
- **Metadata grid (`.t-kv` / `.t-kv2`):** `84px` uppercase label column + value column, `1px solid` row rules. Use two pairs per row (`.t-kv2`) on wide screens (`≥1280px`) so short metadata does not leave half-empty rows; an odd final pair spans full width.
- **Structured record list (`.t-tt` / `.t-row` / `.t-sub`):** Fixed-width columns for structured fields (checkbox, key, tags, status, due/metric) and `minmax(0, 1fr)` for the title, truncated with ellipsis on desktop and stacked into two lines on phones.
- **Chronological stream (`.t-ev` / `.t-tr`):** Fixed-width tabular timestamp on the left (`62–84px`), source tag + single-line message on the right, `1px dashed` separators, subtle `--t-sel` hover highlight to help the eye track across the line.
- **Structured report blocks (`.t-blk`):** `84px` uppercase section label on the left + glyph-prefixed bullet list on the right (`.t-blk-done`, `.t-blk-ver`, `.t-blk-left`, `.t-blk-risk`).
- **Inline forms over modals (desktop) · compact actions + dialog (phone):** On desktop, prefer an inline add form in the panel header (`.t-h-form` + `.t-h-add`), an expandable `<details>` disclosure, a row-level inline drawer with a `3px` orange left border (`.t-process`), or a bottom composer bar (`.t-asst-ask`). On phones (`<768px`), **never** render permanently expanded inputs + checkboxes inside every card of a scrolled list — collapse them to compact action buttons (1-tap instant action with inline `+ note` / `undo`, or `500ms` long-press) that open a top-pinned `<dialog class="t-dialog">` with a comfortable `16px` `<textarea>` above the virtual keyboard. Also use `<dialog class="t-dialog">` for global cross-page capture (e.g. feedback).
- **Inputs (`.t-in`):** Always show a visible edge (`1px solid var(--t-faint)` with a stronger `border-bottom-color: var(--t-dim)` on `--t-paper`) and focus with a crisp `2px solid var(--t-orange)` outline.
- **Empty states = one line or omitted:** Never draw tall empty-state boxes or illustrations. A panel with an add action renders only its header row (`.t-h-form`); a read-only list renders one dim `.t-empty` line; an optional panel with nothing to report is not rendered at all.

---

## 6. Interaction, Live State & Keyboard-First Behavior

- **Keyboard-first affordances:** Surface hotkeys in place rather than hiding them in a help modal — `--t-dim` digit prefixes (`1`–`7`) in sidebar nav, inline key hints in headers (`d defer · f flag`), and `<kbd class="t-kbd">` legends in `.t-status`. Reserve digits `1`–`7` for sidebar navigation; use mnemonic letters for page/sheet tabs so shortcuts never collide. Always ignore shortcuts when `metaKey`/`ctrlKey`/`altKey` is held or an input is focused; submit inline forms on `Enter` and cancel on `Escape`.
- **Mechanical, restrained motion:** Only transform/opacity/background (never layout properties like `width`/`height`), `120–150ms ease-out`, disabled under `prefers-reduced-motion: reduce`:
  - Panel hover (gated by `@media (hover: hover) and (pointer: fine)` so touch taps don't stick): corner ticks expand via `background-size` (`7px → 20px`) and switch to `--t-orange`.
  - List row hover: `3px` orange left bar appears (in `border-collapse` tables, apply `box-shadow: inset 3px 0 0 var(--t-orange)` to `td:first-child`, not `<tr>`) and key + title nudge `3px` right via `transform`.
  - Live data arrival: `.t-fresh` dot breathes out one soft `radial-gradient` glow on `::after` (`1.1s`, never an expanding `box-shadow` ring) and returns to calm idle.
  - Long-press action button: `100ms` deadzone + `400ms` `45°` slanted hatch wedge + `140ms` spring-back (full spec in Section 10; reference `docs/mockups/buttons.html`).
- **Live freshness dot (`.t-fresh`):** Every auto-updating card puts the freshness dot in `.t-h` instead of a `REFRESH` button. Dim = idle, radial glow = updated/fetching, hollow grey ring = stream offline (`html[data-stream="off"]`). Hover shows timestamp tooltip; click forces refresh.
- **Phone degradation (`<768px`):** Preserve the same visual grammar while respecting touch ergonomics — `44px` minimum hit target on **every** interactive control (capture input, theme button, filters, tabs, inline buttons, checkboxes; keep small `.t-chip` / `.t-fresh` visuals intact by expanding their `::after` hit area to `44px`), `16px` font size on all inputs/selects/textareas (prevents iOS zoom), horizontal tab strip (`.t-strip`) replacing the left sidebar, `.t-status` hidden, two-line list rows, no accidental one-tap destructive actions while scrolling, and zero horizontal overflow.

---

## 7. Anti-Patterns ("Never in iamhero")

1. **No rounded SaaS cards, pills, or elevation shadows** on grid surfaces.
2. **No second decorative accent colour** (primary actions are inverted ink `.t-btn-pri` or orange `.t-fill` for submit/capture — no generic blue/purple SaaS CTAs; green / red appear only on the verdict pair `.b-ok` / `.b-bad` — on hover and in the phone hold sweep, never at rest; see Section 10 and `docs/mockups/buttons.html`).
3. **No nested `.t-panel` inside `.t-panel`** — use internal `.t-h` bars and `1px` dividers.
4. **No marketing fluff or pricing-page layouts** (hero banners, feature checkmark cards, gradient badges, oversized avatars, decorative illustrations). Even billing, quotas, and settings look like technical specification sheets.
5. **No SVG icon packs or chart libraries** where typographic glyphs (`◆`, `✓`, `⚑`, `›`) or CSS block meters (`.t-seg`, `.t-hb`) express the data more densely.
6. **No tall empty states or redundant `REFRESH` buttons** on live cards.
7. **No mystery colour:** if you cannot name the row in Section 3's table that justifies a colour, remove the colour.

---

## 8. The 6-Question Spirit Test

Before calling any new component or mockup ready, check:

1. **Monochrome check:** If you desaturate the page to greyscale, is the hierarchy still unmistakable from lines, alignment, weight, and ink inversion alone?
2. **Colour budget:** Does every coloured pixel map cleanly to exactly one channel in Section 3 (orange = accent/focus, cyan = agent/link, `.t-s-*` = status, `.t-c-*` = category)?
3. **Density check:** Can you remove half the whitespace and express this in a `kv`/`kv2` grid, a `28–30px` row table, a `.t-seg` meter, or a `.t-hb` slot strip without losing readability?
4. **Object vs context:** Does the centre hold only the primary object, while logs, telemetry, raw payloads, and secondary tools live in the sticky right sheet?
5. **Keyboard & live contract:** Are primary actions reachable from the keyboard with visible hints, and do live blocks use `.t-fresh` + single-line empty states?
6. **Dual-theme parity:** Does light mode read like crisp squared-paper documentation (`--t-panel-main` brighter than `--t-panel-side`) and dark mode read like a calm control room (`--t-ink` brighter than `--t-side`)?

---

## 9. Evidence & Verification Patterns

How to show **claims and proof** (acceptance scenarios, checks, verdicts — HERO-138, reference `docs/mockups/task-scenarios.html`). The same grammar fits any "was it really done?" surface: delivery checks, CI runs, health probes.

- **Three depths of one object:**
  1. **Block on the parent page** — header + summary strip + run strip + one-line rows, never the evidence itself; links to the page (`open ›`).
  2. **Own page** (`/t/KEY/scenarios`) — the full list in the centre.
  3. **Right sheet on that page** — the selected item's raw context: the check exchange, its history, its spec (tabs with mnemonic keys `c` / `h` / `s`). Raw payloads never sit in the centre (Spirit test 4); the centre keeps a one-line pointer (`GET · body · open in the sheet ›`). The sheet steps back like every side column: `--t-panel-side` card stock in light, `--t-side` ink in dark, its active tab inverted in `--t-side` (not full ink) and no extra fill behind the exchange — status chips keep their colours.
- **Summary strip:** one cell per number (`score`, `shown`, `claimed`, `failed`, `not reported`), `10.5px` uppercase label over an `18px / 800` figure, `1px` solid dividers between cells, a `.t-seg` meter at the right end. Only a bad number takes colour (`failed` in `--t-red-text`).
- **Run strip:** an inverted-ink primary button (`▶ RUN …`, never orange), then one tabular line: a small status square + `last run HH:MM:SS · N checks · P pass · F fail`, then a `--t-dim` note on when it also runs by itself. While running, the line is replaced by `● running N checks…` in orange (in progress = orange).
- **Status rail:** every record row/card has a `3px` left edge from the Section 3 contract — `--t-green` shown (proof iamhero can check, or accepted), `--t-red` failed or rejected, `--t-amber` claimed without proof, `--t-line` not reported. The item open in the sheet adds a `3px` orange **right** edge (pointing into the sheet, leaving the left status rail intact) and the `--t-sel` tint. The rail never animates its width.
- **Evidence lanes:** inside a card, one row per source with a fixed label gutter — `MACHINE` (iamhero ran it), `◆ AGENT` (cyan: the report), `OWNER` (the verdict) — then a square marker, the content, and a tabular time on the right; `1px dashed` between lanes (chronological stream). Each lane highlights on its own hover.
- **Pips and squares:** in one-line rows the lanes shrink to three `7px` squares in order machine · agent · owner (filled = status colour, hollow = nothing yet); an epic row shows one `8px` square per scenario of the subtask. A legend line in the panel footer names the order.
- **Check exchange:** a framed block (`1px` line, `3px` left edge in the column ink; light: a lighter sheet on the card stock, dark: a recessed well `#060606` with a brighter `#3a3935` rule — in dark the side panel equals `--t-panel`, so a tint alone disappears) of three labelled parts, each with a `10.5px` uppercase `› LABEL` row over a `1px` solid rule: `REQUEST` (inverted `GET` chip + the URL in bold), `RESPONSE` (status chip `200 OK` + `size · time · content-type`, then `expect … ✓ met` / `✗ missed`), `BODY · JSON · N keys` (numbered key / value lines, `--t-dim` keys, `COPY` outline action; plain text in a `<details>` when it is not JSON). The failure reason sits above it with a `2px` `--t-red` left rule. History of runs is a `.t-hb` slot strip (`last 24 runs`).
- **Spec:** the Gherkin text with a line-number gutter in `--t-faint`, keywords bold orange, the validation tag in the teal highlighter text colour; folded (`▸ spec · N lines · author · time`) inside a card, open in the sheet.
- **Aggregation (epic):** the parent block sums its subtasks' scenarios (the same strip), one row per subtask with scenarios — key, title, squares, `shown/total` or `N fail` — and its rail is the subtask's worst scenario. Subtasks without scenarios are one `--t-dim` footer line, not rows. The own page groups cards under a subtask header: inverted key + title + count over a `1px` solid rule, never a tinted bar.
- **Tags vs agent:** validation tags are highlighter chips (`@prod` / `@ci` teal, others gray); cyan stays only for what the agent wrote (`◆ AGENT` lane, agent entries in the history).
- **Actions:** on desktop, a single inline row (`note` input + `✓ accept` + `! reject`); on phones (`<768px`), collapse the inline input/checkbox into two semantic long-press buttons (`✓ accept` green, `! reject` red — Section 10) where tap is instant (with inline `+ note` / `undo`) and a `500ms` hold opens the verdict `<dialog class="t-dialog">`. `EDIT` and `×` appear on hover / focus on desktop and stay visible on phones.

---

## 10. Action Buttons & Long-Press Pattern

Reference: `docs/mockups/buttons.html` (kinds, sizes, busy, loading, hold) — it wins over `micro-animations.html` and `task-scenarios.html` where they differ.

### Buttons — `docs/mockups/buttons.html` is the reference
Every button comes from `docs/mockups/buttons.html` (HERO-240). A button that is not there is added there first, then used. One hover per kind; colour appears only where it means something.

- **Default (`.b`):** outline, most actions; hover = orange edge.
- **Primary (`.b-pri`):** ink inversion, one per panel; hover = orange double edge.
- **Positive / danger (`.b-ok` / `.b-bad`):** the verdict pair (`✓ accept` / `! reject`, delete). Outline at rest, **solid green / red fill on hover** — never tinted at rest.
- **Fill (`.b-fill`):** orange, capture / composer send only; hover = inset edge.
- **Chip (`.b-chip`)** 18px, hover = ink inversion; **close (`.b-x`)** hover = red glyph.
- **Sizes:** chip 18 · sm 24 · md 30 (default) · lg 36; on phones (`<768px`) every kind is `44px`, one rule on the button.
- **States:** rest, hover, focus (2px orange outline), pressed (`translateY(1px)`), disabled (50%), busy.
- **Busy (a button's own action in flight):** the **X glass** — two diagonals with dashed caps that drain top → bottom in steps, drawn in the kind's ink, centred over the label, which stays (transparent) so the **button never changes size**. A busy button takes no hover and no second click.
- **Loading (content on its way — a panel, a fragment, a search):** the **dot wave** (`.ld`, `.ld-sm`) — a row of dots stepping up one row in turn, `0.9s`, shown only after `300ms`, inside the one-line empty state, `role="status"`. The X glass is never used for loading, the wave never inside a button.
- **Reduced motion:** the X glass and the wave stand still.

### Long-press dual-action buttons (phone only · tap = instant · hold `500ms` = dialog)
Desktop has no hold: the note field sits inline next to the buttons. The hold sweep and `.tri` use the pair's colour (green for `.b-ok`, red for `.b-bad`); a hold button never takes its kind's hover fill, or the fill would hide the sweep.
Use when a frequent 1-tap action has an optional secondary form (note, rejection reason, defer date, agent instruction) — especially inside scrolled phone lists where permanent inputs bloat cards.

- **Corner affordance (`.tri`):** every button with a hold action carries a **`9×9px` 45° right-angled triangle** in the bottom-right corner, inset `4px` from both edges (`right: 4px; bottom: 4px`, `background: var(--acc)`, `opacity: .7`, the same at rest, on hover and during the hold — the triangle is a marker, not an animation). Reserve `padding-right: 18px` so labels never collide with the triangle.
- **Timing (`100ms` deadzone + `400ms` sweep = `500ms` total):**
  1. **`0–100ms` deadzone:** zero visual hold state, zero press shift — normal clicks and taps execute cleanly without flickering.
  2. **`100–500ms` charge (`400ms`, `cubic-bezier(.15, 0, .85, 1)`):** `translateY(1px)` press-in + **45° slanted hatch wedge** revealed via `clip-path: polygon(0 0, calc(100% + var(--h)) 0, 100% 100%, 0 100%)` over an unstretched `-45deg` diagonal hatch + a matching `2px` `skewX(-45deg)` leading blade. Bind `--w` and `--h` to `offsetWidth`/`offsetHeight` so the wedge edge stays strictly parallel to the 45° hatch at any button height.
  3. **Early release (`<500ms`):** `140ms ease-out` spring-back rewind, then fires the instant 1-tap action.
  4. **Scroll / drag cancel:** `pointermove > 10px` cancels both hold and tap (`touch-action: pan-y; user-select: none; -webkit-touch-callout: none`, suppress `contextmenu`).
  5. **Completion (`500ms`):** `160–180ms` solid `--acc` flash (no slow rewind) + `navigator.vibrate?.(15)` → opens a top-pinned `<dialog class="t-dialog">` focused on a `16px` `<textarea>`.
- **Reversibility & keyboard fallback:** instant tap renders inline `+ note` and `undo` links on the resulting record (no trapped states); keyboard users activate tap with `Enter`/`Space` and open the dialog with `Shift+Enter`.
- **Reduced motion:** under `prefers-reduced-motion: reduce`, disable transitions/sweeps while keeping the `500ms` hold trigger and dialog functional.
