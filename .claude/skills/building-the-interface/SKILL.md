---
name: building-the-interface
description: Builds and reviews Asura's web interface - templ pages, forms, styles and scripts. Use when editing internal/web, web/css, web/static or anything a user sees.
---

# Building the Interface

`web/README.md` describes the design system: colours, type, spacing, components and scripts. Read it before adding markup.

## Rules

- Use the existing components. A page is a `PageHeader` and sections; a form is `FormSection`s that end with `FormActions`.
- The parent owns the space between its children. Templates use no margin, padding or gap utilities, and no page sets its own width.
- Take colours from the tokens. A raw colour breaks the custom themes.
- Show a status as a word and a shape, not only as a colour.
- Keep scripts in `web/static` and pass them data through `data-*` attributes.
- Show an action only to a key that may use it, with the helpers in `access.go`. The service must refuse it too.
- A rejected form comes back with what the user typed and the reason, but never with a credential.

```templ
<form method="POST" action={ templ.SafeURL(p.BasePath + "/widgets") } class="form-page">
	@FormError(p.Rejection)
	@FormSection(Section{ID: "widget-title", Title: "Widget"}) {
		@InputField("text", Field{ID: "name", Label: "Name", Attrs: templ.Attributes{"value": p.Widget.Name, "required": true}})
		<div class="switch-list">
			@SwitchField(Field{ID: "enabled", Label: "Enabled", Attrs: templ.Attributes{"checked": p.Widget.Enabled}})
		</div>
	}
	@FormActions(p.BasePath+"/widgets", "Save")
</form>
```

`proxies.templ` is a complete list and form to copy.

## Verify

Rebuild with `make generate css`, run `go test ./internal/web/... ./web`, then look at it. Start a server on a temporary database and take screenshots:

```sh
dir=$(mktemp -d)
go run ./cmd/asura --setup | tee "$dir/key"    # sign in with this API key
hash=$(awk '/Hash/ {print $3}' "$dir/key")
cat > "$dir/config.yaml" <<YAML
server: {listen: "127.0.0.1:8091"}
database: {path: "$dir/asura.db"}
auth:
  api_keys: [{name: dev, hash: "$hash", super_admin: true}]
  session: {cookie_secure: false}
YAML
go run ./cmd/asura --config "$dir/config.yaml"
```

Check each page you touched:

- 390, 768, 1440 and 1920 px wide, in a dark and a light theme
- empty, full, with long names, and after an error
- scrolled to the bottom
- with the keyboard alone
