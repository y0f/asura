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
| `components.templ` | `PageHeader`, `StatCard`, `StatusPill`, `SeverityPill`, `State`, `Pager`, `RelTime`, `Timestamp`, `EmptyState`, `ToolbarNewButton`, `EditIconLink`, `DeleteButton`, `LongText` |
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
| `surface`, `surface-50`, `-100`, `-200`, `-300` | The page and its tiles, the sidebar, dialogs and menus, selection, strong controls |
| `white`, `muted-light`, `muted` | Text, from strong to weak |
| `line`, `control-line` | Hairlines; the border of an input |
| `brand`, `brand-button` | The logo, links, focus and chart lines; the filled button |
| `ok`, `warn`, `major`, `crit` | Status: grey, amber, orange, red. Always with a word or shape |

Colour is for problems, and blue is the only accent: what works stays grey. Status colours and words
come from `StatusTone`, `StatusColor` and `StatusLabel`, so that pages agree.

**Surfaces.** Everything is flat: a tile is a hairline and an 8px radius on the page colour, a control
has a 6px radius. Only what floats above the page, the class `popover`, has a shadow. No gradients,
blur or background patterns.

**Uptime.** Show it as a number or in a table, and response time as a line, never as a strip or grid of
coloured bars. A percentage says nothing about now, so it has no status colour. A month shows its lowest day.

**Space.** The parent sets the space between its children: `page` and `stack` between sections,
`section` between a heading and its tile, `card` and `fields` inside them, `cluster` in a row of
controls. Templates use no margin, padding or gap utilities.

**Text.** Geist, in the steps of `tokens.css`, from `text-xs` to `text-2xl`; body text is `text-sm`.
Numbers in a column, or that update, get the class `num`. Targets, paths, addresses and code are in
Geist Mono, with `font-mono`. Sizes are in `rem`, so that the size preference works.

**Icons.** [Lucide](https://lucide.dev) icons, under their Lucide names. One icon stands for one
thing, and none is decoration.

**Logo.** `@Wordmark()` is the mark with the name, and `@Mark()` the mark alone. The mark is drawn on a
32x32 grid: show it at 32px or a whole multiple. At smaller sizes use `@WordmarkSmall()`, which has a solid mark.
The favicon files in `web/static` and `docs/assets` are copies; keep them the same.

**Time.** Use `Timestamp` or `RelTime`, which show the visitor's time zone.

## Scripts

| File in `web/static` | Does |
| --- | --- |
| `preferences.js` | Theme and size. Loads before the stylesheet, so that the page does not flash |
| `times.js` | Times in the visitor's zone |
| `shell.js` | Sidebar and command palette. Keeps the focus and opened `details` through live updates |
| `components.js` | Dialogs, confirmation, toasts and copying |
| `forms.js` | Save bar, the warning before leaving, form errors, monitor pickers and the subscriber list |
| `monitors.js`, `monitor-chart.js` | Monitor list, form and chart |
| `notifications-form.js` | Channel form |
| `resources.js` | Groups, tags, escalation policies, rotations, agents, maintenance and imports |
| `appearance.js` | Custom theme |
| `sse-refresh.js` | Live updates, at most one every 2 seconds |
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
