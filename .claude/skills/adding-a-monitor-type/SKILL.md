---
name: adding-a-monitor-type
description: Adds or changes a monitor type (check protocol) or a notification channel in Asura, from the protocol to the form and the docs. Use when editing internal/checker, internal/notifier, or the settings of a monitor or channel.
---

# Adding a Monitor Type

`redis` is a small type with a credential. Find every place that names it with `git grep -niw redis -- internal web/static docs`, and do the same for yours:

| Where | What |
| --- | --- |
| `internal/model` | The settings struct |
| `internal/checker` | The checker, registered in `DefaultRegistry`. A type whose target is a host also goes in `withASCIIHost` |
| `internal/validate/validate.go` | `ValidMonitorTypes`, the error that lists them, and the rules for the target |
| `internal/validate/settings.go` | A `case` with the settings struct. Without it every setting is refused |
| `internal/redact/settings.go` | `MonitorSecretKeys`, if a setting is a credential |
| `internal/redact/monitor_edit.go` | What counts as a change of destination |
| `internal/model/proxy.go` | Whether it can use a proxy |
| `internal/api/agent_protocol.go` | Whether agents can run it |
| `internal/web/monitor_form_data.go`, `monitor_settings_form.go` | Filling and reading the form |
| `internal/web/views` | `TypeLabel` in `helpers.go`, the lists in `monitors.go` and `monitorform.go`, with the conditions it can fill in `conditionTypes`, the fields in `monitorform_types.templ` |
| `web/static/monitors.js` | An example target in `TARGET_EXAMPLES` |
| `internal/apidocs/openapi.yaml` | The type and its settings |
| `docs/monitors.md` | What it checks, its settings and an example |
| `cmd/readmeart/facts.go` | Its group in the README picture. Run `make readme-art`, then correct the count in `README.md` and `docs/index.md`, and the picture's alt text |

## Checkers

`internal/checker/redis.go` shows the shape.

- Dial through `monitorDialer`, which refuses private addresses and follows the monitor's proxy, or through `internal/safenet`.
- The target is hostile: bound every read, set a deadline, and never trust a length it sends.
- A target that fails is a `Result` with status `down` and a message. An `error` means that Asura could not run the check.
- Messages are stored and shown. Leave out credentials and response bodies.

## Notification Channels

Follow `gotify` the same way: `git grep -nil gotify -- internal web/static docs`. Besides the form and `docs/notifications.md`, a channel needs:

- `internal/notifier`: a sender that uses `postJSON`, registered in `notifier.go`. Return `permanent(err)` for a failure that a retry cannot fix. Pass on the delivery ID if the provider accepts one, because an alert can be sent twice.
- `internal/validate`: the list of types in `validate.go` and a `case` in `settings.go`.
- `internal/redact`: `NotificationSecretKeys`, and `notification_destination.go` for where the credential goes.
- `internal/apidocs/openapi.yaml`: the type in `ChannelInput`. Run `make readme-art`, then correct the count in `README.md` and `docs/index.md`.

## Verify

Test against a real local listener: success, refusal, a timeout, and a reply that is malformed, endless or too large. Then create one in the interface, edit it without retyping the credential, and check that it still works.

```sh
go test -race ./internal/checker ./internal/notifier ./internal/validate ./internal/redact ./internal/web/...
```
