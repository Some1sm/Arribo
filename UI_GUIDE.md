# UI Guide — Arribo! Transit Design System

Authoritative reference for user interface patterns, button aesthetics, design tokens, and component conventions across the Arribo! Mataró transit platform.

---

## 1. Design System Philosophy

Arribo! is a high-precision transit telemetry platform for Catalonia-wide public transit (originating from Mataró Bus Urbà L1–L8). The interface is built on three core visual pillars:

1. **Telemetry Precision (Emerald Accent)**: The signature brand color is Emerald (`--brand`: `#34d399` in Dark mode, `#006950` in Light mode), representing live, real-time GPS telemetry and what is selected or interactive.
2. **Opaque Depth**: Surfaces utilize multi-layered elevation tokens (`--bg-surface`, `--bg-surface-elevated`, `--bg-surface-glass`, `--bg-surface-panel`), shadows and crisp micro-borders (`1px solid var(--border-subtle)`). Never use `backdrop-filter`: the live map moves under these surfaces, so the GPU would redo the blur every frame. Overlays use a darker scrim instead.
3. **Tactile Micro-Interactions**: Interactive buttons respond to user intent with property-specific transitions (`150ms cubic-bezier(0.2, 0, 0, 1)` via `--btn-transition`, while general motion tokens use `--ease-out: cubic-bezier(0.16, 1, 0.3, 1)`), subtle hover elevation (`translateY(-1px)`), active press compression (`translateY(0)`), and high-contrast accessible `:focus-visible` rings.

---

## 2. Standardized Design Tokens

All buttons and interactive controls reference CSS Custom Properties defined in `:root` and `[data-theme="light"]` inside `public/css/core/tokens.css`.

### 2.0 Modular Stylesheet Architecture

Stylesheets are organized into modular slices behind four `@import`-only entrypoints in `public/css/`:

- **Entrypoints**:
  - `public/css/base.css` — shared `core/` and cross-page `components/` slices only (zero `screens/*` imports; imported on all pages).
  - `public/css/index.css` — main screen (`index.html`) component and screen slices loaded after `base.css`.
  - `public/css/plan.css` — journey planner layout and advanced-option slices (`public/css/plan/`).
  - `web/src/styles/dades.css` — Observatori heatmap, scorecard, table, chart, incident, health, GPS-gap, monthly, and rail slices (`web/src/styles/dades/`).
- **Slice directories**:
  - `public/css/core/` — `tokens.css`, `reset.css`, `motion.css`, `utilities.css`.
  - `public/css/components/` — `design-system.css` plus sibling component sheets (`header.css`, `buttons.css`, `departures.css`, `favorites.css`, `modals.css`, etc.).
  - `public/css/screens/` — screen-specific sheets (`line-workspace.css`, `landing-desktop.css`, `landing-mobile.css`, `planner.css`, `data-page.css`, `responsive.css`, etc.).
  - `web/src/styles/dades/` & `public/css/plan/` — page-scoped slices for `/dades` and `/plan`.
- **Bundling & minification**: In development the browser resolves the `@import` graph natively; at Docker build time `scripts/minify_public.js` uses `scripts/lib/css_bundle.js` (`bundleCss`) to inline all relative `@import` slices in exact cascade order into each top-level entrypoint, minify them with esbuild, and remove the slice subdirectories. Frontend tests use `test/helpers/frontendLoader.cjs` (`fl.bundleCss` / `fl.readAllCss`) to inspect the bundled CSS.

### 2.0.1 Design System v1 (use these in new code)

The Arribo! Design System (tokens, 7 components, usage rules) is the reference. Components read tokens only: a component never carries its own `[data-theme="light"]` override, and a theme is one block of token values. `test/design_system_test.js` checks that every `var()` is defined, that the pairs below are 4.5:1 or better in both themes, and holds a ratchet on hard-coded colours, light overrides and inline styles (they may only go down).

| Token | Dark | Light | Use |
|---|---|---|---|
| `--brand` / `--brand-strong` / `--brand-soft` / `--brand-tint` | `#34d399` / `#10b981` / `#6ee7b7` / 14% | `#006950` / `#00523e` / `#00795c` / 9% | Live, selected, links, progress; tint is the selected ground |
| `--action` / `--action-hover` / `--on-action` | `#34d399` / `#6ee7b7` / `#042f20` | `#006950` / `#00523e` / `#ffffff` | The one primary action, active pills and tabs. Dark ink in dark mode: white on emerald was 2.5:1 |
| `--text-muted` | `#9aa0a6` | `#5f6368` | Hints and timestamps (was `#71717a`, 3.4:1 on elevated dark) |
| `--border-control` | `#747981` | `#7e8389` | Resting form input & select borders (≥ 3:1 WCAG 2.2 SC 1.4.11 non-text contrast on all surfaces) |
| `--focus-ring` | `#6ee7b7` | `#006950` | Solid 2px `:focus-visible` outline (`outline-offset: 2px`) |
| `--status-live` / `-estimated` / `-scheduled` / `-regulating`, `--danger` (+ `-tint`) | emerald / `#fbbf24` / `#60a5fa` / `#d8b4fe` / `#fb7185` | emerald / `#92400e` / `#0b57d0` / `#7e22ce` / `#b91c1c` | Fresh GPS, GPS lost (estimated), timetable only, regulating, errors. Never decorative |
| `--punct-early` / `-on-time` / `-late` / `-severe` | aliases of scheduled / brand / estimated / danger | same | Punctuality, always with the word or signed minutes |
| `--line-1` … `--line-8`, `--on-line-N` | operator colours | same | Line identity only; ink is dark on L1, L3-L7, white on L2, L8 |
| `--radius-xs` … `--radius-xl`, `--radius-full` | 4 / 6 / 8 / 12 / 16 / 9999px | same | Chips / pills / buttons and inputs / cards / modals / nav pills and dots |
| `--space-1` … `--space-8` | 4 / 6 / 8 / 12 / 16 / 20 / 24 / 32px | same | Gaps and padding |
| `--bus-*` | illustration palette | light variant with outline | The Volvo 7900 bus illustration only |

The older names below stay valid (several now carry the corrected values) and are migrated screen by screen: `--c10-primary*`, `--brand-primary` and `--accent-live` → `--brand*`; `--accent-warning` / `-scheduled` / `-danger` / `-regulating` → the status tokens; `--border-focus` → `--focus-ring` for outlines. Names the code used without defining (`--bg-elevated`, `--bg-secondary`, `--bg-card`, `--color-on-time`…) are now defined as aliases.

### 2.0.2 Design System v1 components (the component layer)

The seven components of the Arribo! Design System live in `public/css/components/design-system.css` (imported by `public/css/base.css`, block "DESIGN SYSTEM v1 — COMPONENT LAYER", sourced from the design system's `components/bundle.css`), alongside sibling component sheets in `public/css/components/`. **All new markup uses them**; old classes move onto them screen by screen, as each component's "Replaces" list in the design system says.

| Component | Markup | Notes |
|---|---|---|
| Button | `<button class="btn btn-primary">` (+ `btn-secondary`, `btn-ghost`, `btn-danger`; modifiers `btn-sm`, `btn-icon`) | One primary per view. |
| SegmentedControl | `.pill-group[role=group][aria-label]` holding `.pill` buttons; active one `.is-active` + `aria-pressed="true"` | Period, line, view mode. |
| NavPill | `<a class="nav-pill">` with `aria-current="page"` on the current page | Header navigation. |
| StatusChip | `.chip` + `chip-live` / `-estimated` / `-scheduled` / `-regulating` / `-on-time` / `-late` / `-severe` / `-neutral` (`chip-plain` drops the dot) | Always with a word or signed minutes. |
| LineBadge | `.line-badge` with `--line-color` / `--line-ink` from the catalog; `line-1` … `line-8` classes as Mataró's fallback | See below. |
| Card | `.card` > `.card-header` (`.card-title`, `.card-subtitle`) and `.card-inset` for nested grounds | Never a card in a card. |
| KpiTile | `.kpi` > `.kpi-label`, `.kpi-value` (`is-good` / `is-warn` / `is-bad` / `is-info`), `.kpi-note` | A few headline figures per page. |

- **Shared names are scoped.** Where an old class already had the name (`.btn-primary`, `.btn-secondary`, `.btn-sm`, `.btn-icon`, `.card-title`), the design-system rule only applies inside its component (`.btn.btn-primary`, `.card .card-title`), so unmigrated screens keep their look. Always write the full form (`class="btn btn-primary"`).
- **Line colours come from data.** A line's colour and ink are the operator's (GTFS `route_color` / `route_text_color`; Mataró's values from its catalog), set on the badge as `--line-color` / `--line-ink`. Nothing is computed from the colour at runtime. With no colour the badge falls back to `bg-surface-elevated` / `text-primary`.
- **How:** `/api/lines` gives each line `agencyId` and `textColor` and lists the `operators` (name, mode, bounds, starting view). `TransitUtils.applyLineColors(lines)` writes one `<style id="arribo-line-colors">` with a rule per line on `[data-line="<operator>:<id>"]`; badges only carry `data-line` (`TransitUtils.lineKey(line)`), never inline colours. `TransitUtils.serviceArea()` gives maps their starting view and the geolocation check its area.
- No `[data-theme="light"]` overrides inside components; L7's outline uses `border-strong` in both themes.

### 2.1 Color & Surface Tokens

| Token | Dark Mode Value | Light Mode Value | Description |
|---|---|---|---|
| `--c10-primary` | `#34d399` | `#006950` | Primary transit emerald accent (alias of `--brand`) |
| `--c10-primary-dark` | `#10b981` | `#00523e` | Deep emerald (`--brand-strong`) |
| `--c10-primary-light` | `#6ee7b7` | `#00795c` | Light emerald (`--brand-soft`) |
| `--c10-primary-glow` | `rgba(52, 211, 153, 0.18)` | `rgba(0, 105, 80, 0.16)` | Emerald glow for active buttons and cards |
| `--bg-main` | `#111315` | `#f3f4f6` | Page root background |
| `--bg-surface` | `#1b1d20` | `#ffffff` | Primary container surface |
| `--bg-surface-elevated` | `#25282c` | `#eef0f3` | Elevated card & button surface |
| `--bg-surface-glass` | `#1b1d20` | `#ffffff` | Opaque Material 3 glass surface overlay |
| `--border-subtle` | `rgba(255, 255, 255, 0.09)` | `rgba(31, 31, 31, 0.1)` | Standard divider & card border |
| `--border-strong` | `rgba(255, 255, 255, 0.18)` | `rgba(31, 31, 31, 0.2)` | Button border & emphasized divider |
| `--border-control` | `#747981` | `#7e8389` | Interactive form input & select border (≥ 3:1 contrast) |
| `--border-focus` | `#34d399` | `#006950` | Focused input border highlight |
| `--focus-ring` | `#6ee7b7` | `#006950` | Accessible 2px `:focus-visible` outline ring |

### 2.2 Button Tokens

| Token | Value | Description |
|---|---|---|
| `--btn-font-family` | `var(--font-sans)` (`Geist`) | Button typeface |
| `--btn-font-weight` | `600` | Semi-bold typographic hierarchy |
| `--btn-radius-sm` | `8px` | Compact buttons (table actions, badges) |
| `--btn-radius-md` | `12px` | Standard rectangular action buttons |
| `--btn-radius-lg` | `16px` | Large modal / hero buttons |
| `--btn-radius-pill` | `9999px` | Fully rounded filter pills and header nav |
| `--btn-transition` | `background-color 150ms cubic-bezier(0.2, 0, 0, 1), border-color 150ms cubic-bezier(0.2, 0, 0, 1), color 150ms cubic-bezier(0.2, 0, 0, 1), transform 150ms cubic-bezier(0.2, 0, 0, 1), box-shadow 150ms cubic-bezier(0.2, 0, 0, 1), opacity 150ms cubic-bezier(0.2, 0, 0, 1)` | Property-specific micro-interaction timing |
| `--btn-primary-bg` | `var(--action)` | Primary fill, flat (no gradient) |
| `--btn-primary-shadow` | `none` | Primary resting shadow (flat) |
| `--btn-secondary-bg` | `var(--bg-surface-elevated)` | Secondary resting surface |

---

## 3. Button Hierarchy & Component Patterns

### 3.1 Primary Brand Action (`.btn-primary`)

Used for main calls-to-action (e.g., sharing reports, pagination, primary modal confirmation).

```html
<button type="button" class="btn-primary">
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
    <!-- icon svg -->
  </svg>
  <span>Acció Principal</span>
</button>
```

**Visual Spec:**
- **Background**: `var(--btn-primary-bg)` (`var(--action)`, flat)
- **Text Color**: `var(--btn-primary-color)` (`var(--on-action)`, dark ink in dark mode, white in light)
- **Border**: `1px solid var(--btn-primary-border)` (`var(--action)`)
- **Border Radius**: `12px` (`--btn-radius-md`)
- **Shadow**: `none` (`--btn-primary-shadow`)
- **Hover**: Lift `transform: translateY(-1px)`, background/border `var(--action-hover)`, shadow `var(--btn-primary-shadow-hover)` (`var(--shadow-sm)`)
- **Active**: `transform: translateY(0)`, shadow `0 1px 4px var(--c10-primary-glow)`

---

### 3.2 Secondary / Surface Action (`.btn-secondary`, `.btn-csv-export`, `.btn-change-line`, `.btn-back-to-landing`)

Used for secondary operations, exports, filters, and modal navigation.

```html
<button type="button" class="btn-secondary">
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
    <!-- icon svg -->
  </svg>
  <span>Acció Secundària</span>
</button>
```

**Visual Spec:**
- **Background**: `var(--btn-secondary-bg)` (`var(--bg-surface-elevated)`)
- **Text Color**: `var(--btn-secondary-color)` (`var(--text-primary)`)
- **Border**: `1px solid var(--btn-secondary-border)` (`var(--border-subtle)`)
- **Border Radius**: `12px` (`--btn-radius-md`)
- **Shadow**: `none` (`--btn-secondary-shadow`)
- **Hover**: Lift `transform: translateY(-1px)`, `background: var(--btn-secondary-bg-hover)` (`var(--bg-surface-hover)`), `color: var(--btn-secondary-color-hover)` (`var(--text-primary)`), `border-color: var(--btn-secondary-border-hover)` (`var(--border-strong)`), shadow `var(--btn-secondary-shadow-hover)` (`var(--shadow-sm)`).
- **Active**: `transform: translateY(0)`, `background: var(--bg-surface)`, shadow `none`.

---

### 3.3 Segmented Control & Filter Pills (`.line-filter-tab`, `.observatori-pill-btn`, `.incident-filter-pill`, `.incident-view-mode-tab`, `.landing-filter-tab`)

Used for multi-option switchers, timeframes, line pickers, and view mode tabs.

```html
<!-- Dock Container -->
<div class="line-picker-filter-tabs" role="tablist">
  <button type="button" class="line-filter-tab active" role="tab" aria-selected="true">
    <span>24 hores</span>
  </button>
  <button type="button" class="line-filter-tab" role="tab" aria-selected="false">
    <span>48 hores</span>
  </button>
</div>
```

**Visual Spec:**
- **Container**: Glassmorphic dock `background: var(--bg-main)` or `var(--bg-surface-elevated)`, `border: 1px solid var(--border-subtle)`, rounded `8px` (`--btn-radius-md`), padding `2px` to `4px`.
- **Idle Item**: `background: transparent`, `color: var(--text-secondary)`, `border: 1px solid transparent`, `border-radius: 6px`.
- **Hover Item**: `background: rgba(255, 255, 255, 0.08)` (Dark) / `rgba(0, 0, 0, 0.05)` (Light), `color: var(--text-primary)`, `transform: translateY(-1px)`.
- **Active Item**: `background: var(--action) !important`, `color: var(--on-action) !important`, `border-color: var(--c10-primary) !important`, `box-shadow: 0 2px 10px var(--c10-primary-glow) !important`.
- **Toolbar Wrapper**: Controls that contain multiple segmented docks should wrap them inside an unboxed flex toolbar (`.observatori-filter-toolbar`) with `flex-wrap: wrap; gap: 0.5rem;`.
- **Full-Width View Mode Docks**: For full-width switcher bars (`.incident-view-mode-tabs-container`), child tabs (`.incident-view-mode-tab`) expand equally with `flex: 1 1 0; min-width: 0; text-align: center; justify-content: center;` to fill the container rectangle cleanly without dead space. Titles and badge metadata are wrapped in `.incident-tab-title` and `.incident-tab-meta` to keep text, icons, and counter ranges atomic when wrapping. On mobile viewports (≤ 768px), the container stacks vertically (`flex-direction: column`) with `width: 100%` full-width touch targets.

---

### 3.4 Header Navigation Pill (`.btn-header-nav`)

Used in top navigation bars across all five HTML shells (`index.html`, `plan.html`, `web/dades.html`, `fonts.html`, `sobre.html`).

```html
<a href="/dades" class="btn-header-nav">
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
    <!-- icon svg -->
  </svg>
  <span>Dades</span>
</a>
```

**One style for every destination:** transparent ground, `var(--text-secondary)` label, `1px solid var(--border-strong)`, `--radius-full`; hover `var(--bg-hover-strong)` with `var(--text-primary)` and a `--brand-strong` border; the current page (`aria-current="page"`) in `--brand` on `--brand-tint`. The old per-destination hues (`.map-btn` green, `.planner-btn` violet, `.journalism-btn` sky, `.incidents-btn` amber) are retired; the classes may stay in the markup but carry no colour.

---

### 3.5 Circular Icon Buttons (`.btn-icon`, `.modal-close-btn`)

Used for theme toggle, audio alarms, refresh, and dialog close controls.

```html
<button type="button" class="btn-icon" aria-label="Canviar tema clar o fosc">
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
    <!-- icon svg -->
  </svg>
</button>
```

**Visual Spec:**
- **Dimensions**: `36px × 36px` (or `32px × 32px` in compact toolbars).
- **Border Radius**: `50%`.
- **Border**: `1px solid var(--border-subtle)`.
- **Hover**: `background: var(--bg-surface)`, `border-color: var(--border-focus)`, `transform: translateY(-1px)`, `box-shadow: 0 2px 8px rgba(0, 0, 0, 0.25)`.
- **Close Modal Hover**: `background: var(--c10-primary)`, `color: #ffffff`, `box-shadow: 0 2px 10px var(--c10-primary-glow)`.

---

### 3.5b Location permission

Never open the browser's location dialog on page load. `TransitMap.autoLocateUser()` locates only when permission is already granted; otherwise the map shows a dismissible "Enable your location" button. Every other request must also start from a button the user presses (GPS in the planner, nearby stops, arrival alarm), never from a plain click on the map.

### 3.6 Contextual Table & Report Actions (`.btn-locate-incident-stop`, `.btn-report-action`)

Used for in-table geographic stop locator and report exports with semantic color coding and verified WCAG AA contrast.

```html
<!-- Table Locate Button (Sky Blue Accent) -->
<button type="button" class="btn-locate-incident-stop" title="Veure aquesta parada al mapa">
  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
    <polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6"/>
    <line x1="8" y1="2" x2="8" y2="18"/>
    <line x1="16" y1="6" x2="16" y2="22"/>
  </svg>
  <span>Mapa</span>
</button>

<!-- Semantic Report Copy: Investigation (Rose) -->
<button type="button" class="btn-report-action btn-report-investigation">
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
    <rect x="9" y="9" width="13" height="13" rx="2" ry="2"/>
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>
  </svg>
  <span>Copiar informe d'investigació</span>
</button>

<!-- Semantic Report Copy: Anomalies (Amber) -->
<button type="button" class="btn-report-action btn-report-anomalies">
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
    <rect x="9" y="9" width="13" height="13" rx="2" ry="2"/>
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>
  </svg>
  <span>Copiar informe d'anomalies</span>
</button>
```

**Semantic Color Tokens:**
- **Investigation / Critical**: Dark: `#fb7185` on `rgba(244, 63, 94, 0.12)`; Light: `#be123c` on `rgba(225, 29, 72, 0.08)`. Solid hover: `#e11d48` with `#ffffff` text.
- **Anomalies / Warning**: Dark: `#f59e0b` on `rgba(245, 158, 11, 0.12)`; Light: `#b45309` on `rgba(217, 119, 6, 0.08)`. Solid hover: `#d97706` with `#ffffff` text.
- **Stop Locator**: Dark: `#38bdf8` on `var(--bg-surface-elevated)`; Light: `#0284c7` on `var(--bg-surface)`. Solid hover: `#0284c7` with `#ffffff` text.

---

## 4. Accessibility & Interaction Guidelines

1. **Always Provide `:focus-visible`**:
   Never use `outline: none` without a high-visibility replacement. The standard outline is:
   ```css
   outline: 2px solid var(--focus-ring);
   outline-offset: 2px;
   ```
2. **Touch Target Size**:
   All interactive buttons have a minimum hit area of at least 32px height (desktop) and 40px (mobile) with `touch-action: manipulation` and `-webkit-tap-highlight-color: transparent`.
3. **Typography**:
   All buttons use `font-family: inherit` with `font-weight: 700` and `user-select: none`.
4. **Disabled States**:
   Disabled buttons use `opacity: 0.45; pointer-events: none; cursor: not-allowed;` with no hover lift or shadow.
