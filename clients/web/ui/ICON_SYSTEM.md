# NERV Console Font Awesome Pro+ Sharp Icon System

## 1. Single Source of Truth
All 60 vendored **Font Awesome Pro+ 7.3.1 Sharp** SVGs live under:
`clients/web/ui/shell-ui/src/main/webapp/vendor/fontawesome/{sharp-regular,sharp-solid,brands}/`

Running `node clients/web/ui/shell-ui/assemble-assets.mjs` compiles those SVGs into two synchronized artifacts:
1. `clients/web/ui/shell-ui/src/main/webapp/nerv-icon-sprite.svg` — `<symbol id="fa-{style}-{name}">` sprite.
2. `clients/web/ui/shell-ui/src/main/webapp/js/00-0-icon-registry.js` — `window.__nervIcons` runtime registry (`version: "7.3.1-sharp"`, `count: 60`).

### Consumption Across Layers (Zero Duplicated `<path>` Strings)
- **Shell UI (`shell-ui`)**: Uses `window.__nervIcons.svg(name, opts)`, `pair(name)`, `forStatus(status, opts)`, `forDomain(domain, opts)`, and `forBrand(brand, opts)`.
- **Optional Feature Packages (`packages/{repo,connector,releases,stages}/bundle.mjs`)**: Consumes `globalThis.__nervIcons` directly for domain headers and action icons.
- **GWT (`ui-components/.../Icons.java`)**: Stores only `(name, style)` descriptors and delegates `Icons.create(...)` / `Icons.update(...)` to `window.__nervIcons` with zero hardcoded `<path>` strings in Java.

## 2. Semantic Icon Mapping & Regular ↔ Solid Contrast
- **Active Contrast Rule**: Use `sharp-regular` for default/inactive states and `sharp-solid` for selected/active/emphasized states (`window.__nervIcons.forStatus(status, { active: true })` / `Icons.forStatus(status, true)`).

| Category | Semantic Key | Icon Name | Default / Active Style |
|---|---|---|---|
| **Status** | `running` | `bolt` | `solid` |
| **Status** | `active`, `live` | `wave-pulse` | `regular` |
| **Status** | `waiting`, `blocked_on_decision` | `bell-exclamation` | `regular` |
| **Status** | `blocked` | `ban` | `regular` |
| **Status** | `denied`, `locked` | `lock` | `regular` |
| **Status** | `done`, `completed` | `circle-check` | `regular` → `solid` |
| **Status** | `passed`, `verified` | `shield-check` | `regular` → `solid` |
| **Status** | `failed`, `error`, `warn` | `triangle-exclamation` | `regular` → `solid` |
| **Domain** | `cases`, `case` | `folder-open` | `regular` → `solid` |
| **Domain** | `bug`, `issues` | `bug` | `regular` |
| **Domain** | `releases`, `release` | `rocket` | `regular` → `solid` |
| **Domain** | `pr`, `repo` | `code-branch` | `regular` |
| **Domain** | `stages`, `pipeline` | `diagram-project` | `regular` |
| **Domain** | `hub`, `artifacts` | `box-archive` | `regular` → `solid` |
| **Domain** | `companions`, `seats` | `users` | `regular` → `solid` |
| **Domain** | `agents`, `runtime` | `server` | `regular` → `solid` |
| **Domain** | `cost` | `chart-column` | `regular` → `solid` |
| **Domain** | `settings` | `gears` | `regular` → `solid` |
| **Domain** | `inbox` | `inbox` | `regular` → `solid` |
| **Domain** | `connector` | `globe` | `regular` |
| **Brand** | `github`, `gitlab`, `jira`, `slack` | same name | `brands` (+ `arrow-up-right-from-square` for external links) |

## 3. Size Tokens (`00-tokens.css` & `01-shell-layout.css`)
- `--nerv-icon-xs: 12px` (`data-icon-size="xs"`) — inline badges, compaction chips, activity markers
- `--nerv-icon-sm: 14px` (`data-icon-size="sm"`) — eyebrows, chips, compact buttons, table cells
- `--nerv-icon-md: 16px` (`data-icon-size="md"`) — default `.fa-icon`, topbar buttons (`#page-help-tour`, `#refresh`)
- `--nerv-icon-lg: 20px` (`data-icon-size="lg"`) — prominent callouts and dialog headers

## 4. Accessibility Guardrails
- Decorative icons **must** carry `aria-hidden="true"` (automatically applied by `window.__nervIcons.svg()` when `ariaLabel` is omitted).
- Meaningful standalone icons pass `{ ariaLabel }` which sets `role="img"` + `aria-label="..."` and omits `aria-hidden`.
- Icon-only buttons (`#page-help-tour`, `#refresh`, etc.) must preserve KO/EN `aria-label` and visible `:focus-visible` outlines.
