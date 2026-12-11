# Asura frontend

Pages are rendered in Go with [templ](https://templ.guide), and use [HTMX](https://htmx.org),
[Alpine.js](https://alpinejs.dev) and [Tailwind CSS v4](https://tailwindcss.com). There is no Node and no npm.

| Path | Holds |
| --- | --- |
| `internal/web/views/*.templ` | The pages, the app shell (`layout.templ`) and the shared components |
| `web/css` | Design tokens, element defaults and shared classes |
| `web/static` | Scripts, fonts and the generated `tailwind.css`, all embedded in the binary |

After a change to a template or stylesheet, run `make generate css` and commit the result.
`make watch` rebuilds the stylesheet on every save.

## Components

Look here before you write markup:

| File in `internal/web/views` | Components |
| --- | --- |
| `components.templ` | `PageHeader`, `StatCard`, `StatusPill`, `SeverityPill`, `StateDot`, `Pager`, `RelTime`, `Timestamp`, `EmptyState`, `ToolbarNewButton`, `EditIconLink`, `DeleteButton` |
| `dialogs.templ` | `FormModal`, `ConfirmModal`, `Toast` |
| `forms.templ` | `FormSection`, `FormActions`, `FormError`, `InputField`, `SelectField`, `TextAreaField`, `CodeField`, `SwitchField`, `SecretField`, `PayloadField`, `SecretURLField` |
| `icons.templ` | `Icon` |

- A page starts with `PageHeader`, which holds its only `<h1>`.
- A form page is a `form-page` of `FormSection`s that ends with `FormActions`. A form in a dialog is
  a `fields` element that ends with `DialogActions`.
- Set a field's `Width` to fit what it holds, so that short fields share a row.
- Use a switch to turn something on or off, and a checkbox to pick from a list or clear a saved value.
- A saved secret uses `SecretField`, `PayloadField` or `SecretURLField`. Never render one into HTML.
- Every control has a label. A button with only an icon has an `aria-label`.
- A view has at most one filled button, and a tile never holds another tile.

## Style

**Colour.** Use the utilities made from the tokens, such as `bg-surface`, `text-muted` and
`border-line`. Raw Tailwind colours and hex values break the light and custom themes. Text needs a
contrast of 4.5:1.

| Token | Use |
| --- | --- |
| `surface`, `surface-50`, `-100`, `-200`, `-300` | The page, cards and inputs, dialogs, hover, strong controls |
| `white`, `muted-light`, `muted` | Text, from strong to weak |
| `line`, `line-light`, `control-line` | Borders. `control-line` is for controls |
| `brand`, `brand-button` | Links, focus and selection; the filled button |
| `ok`, `warn`, `major`, `crit` | Status: blue, amber, orange, red. Always with a word or shape |

Status colours and words come from `StatusTone`, `StatusLabel` and `UptimeTone`, so that pages agree.

**Space.** The parent sets the space between its children: `page` and `stack` between sections,
`section` between a heading and its tile, `card` and `fields` inside them, `cluster` in a row of
controls. Templates use no margin, padding or gap utilities.

**Text.** Use the steps in `tokens.css`, from `text-2xs` to `text-3xl`; body text is `text-sm`.
Numbers in a column, or that update, get the class `num`. Sizes are in `rem`, so that the size
preference works.

**Glass.** Only the sidebar, the top bar and popovers blur what is behind them. A blur on every tile
makes long pages slow.

**Icons.** [Lucide](https://lucide.dev) icons, under their Lucide names. One icon stands for one
thing, and none is decoration. The logo, `@Wordmark()`, is pixel art: show it at 53x11 or a whole
multiple.

**Time.** Use `Timestamp` or `RelTime`, which show the visitor's time zone.

## Scripts

| File in `web/static` | Does |
| --- | --- |
| `preferences.js` | Theme and size. Loads before the stylesheet, so that the page does not flash |
| `times.js` | Times in the visitor's zone |
| `shell.js` | Sidebar and command palette |
| `components.js` | Dialogs, confirmation, toasts and copying |
| `forms.js` | Save bar, the warning before leaving, form errors and monitor pickers |
| `monitors.js`, `monitor-chart.js` | Monitor list, form and chart |
| `notifications-form.js` | Channel form |
| `resources.js` | Groups, tags, escalation policies, rotations, agents, maintenance and imports |
| `appearance.js` | Custom theme |
| `sse-refresh.js` | Live updates |
| `status-page.js` | Public status page |

- No script is inline in a template. Pass data in `data-*` attributes.
- A script registers its components with `Alpine.data` on `alpine:init`. `alpine.min.js` is last in
  `shellScripts`, so add yours before it.
- A sidebar link replaces only `#content`, so scripts run once for each full page load.
- Link static files with `Asset(basePath, name)`, which adds a hash to the URL. Build query strings
  with `url.Values`.

## Bundled libraries

`vendor.json` lists each library and font with its version, source and SHA-256.
`static/third-party-notices.txt` holds the licences. To update a library, copy the files from a
verified release, update both, run `go test ./web` and look at every page.
