---
name: building-the-interface
description: Builds and reviews Asura's web interface, including templ pages, forms, styles, scripts and public status pages. Use when editing internal/web, web/css, web/static or anything a user sees.
---

# Building the Interface

`web/README.md` describes the design system: components, tokens, type, spacing and scripts. Read it before you add markup. `internal/web/views/proxies.templ` is a complete list and form to copy.

## The design

- Quiet and flat: hairlines, one surface colour, no shadows except on what floats, no gradients or decoration.
- Colour means a problem. What works stays grey, blue is the only accent, and a status always has a word or a shape too.
- Uptime is a number or a table, and response time is a line. Never draw uptime as a strip, row of ticks or grid of coloured blocks.
- Problems come first: what is down leads a list or page.

## Rules

- Use the existing components. A page is a `PageHeader` and sections; a form is `FormSection`s that end with `FormActions`.
- The parent owns the space between its children. Templates use no margin, padding or gap utilities, and no page sets its own width.
- Take colours from the tokens in `web/css/tokens.css`. A raw colour breaks the light and custom themes.
- Keep scripts in `web/static` and pass them data through `data-*` attributes.
- Show an action only to a key that may use it, with `p.Can` or, for one monitor, `p.CanMonitor`. The service must refuse it too.
- A rejected form comes back with what the user typed and the reason, but never with a credential.

## Look at it

Templates, styles and scripts are embedded in the binary, so a running server keeps showing the old ones. After every change, generate, build and restart, in that order. `make generate css` needs the Tailwind CLI, see `CONTRIBUTING.md`.

```sh
make generate css
go test ./internal/web/... ./web

dir=$(mktemp -d)
go build -o "$dir/asura" ./cmd/asura
"$dir/asura" --setup > "$dir/key"    # sign in with this API key
hash=$(awk '/Hash/ {print $3}' "$dir/key")
cat > "$dir/config.yaml" <<YAML
server: {listen: "127.0.0.1:8091"}
database: {path: "$dir/asura.db"}
auth:
  api_keys: [{name: dev, hash: "$hash", super_admin: true}]
  session: {cookie_secure: false}
YAML
"$dir/asura" --config "$dir/config.yaml"    # keeps running: start it in the background
```

The database starts empty. Add what the page needs through the API, with the key in `X-API-Key`. Then take screenshots with a headless browser and look at each page you touched:

- 390, 768, 1440 and 1920 px wide, in a dark and a light theme
- empty, full, with long names, and after an error
- scrolled to the bottom
- with the keyboard alone
- as a key with few permissions
