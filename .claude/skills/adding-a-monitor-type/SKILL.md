---
name: adding-a-monitor-type
description: Adds or changes a monitor type (check protocol) or a notification channel in Asura. Use when editing internal/checker, internal/notifier, or the settings of a monitor or channel.
---

# Adding a Monitor Type

`redis` is a small type with a credential. Find every place that names it with `git grep -niw redis -- internal web/static docs`, and do the same for yours:

| Where | What |
| --- | --- |
| `internal/model` | The settings struct |
| `internal/checker` | The checker, registered in `DefaultRegistry` |
| `internal/validate/validate.go` | `ValidMonitorTypes`, the error that lists them, and the rules for the target |
| `internal/validate/settings.go` | A `case` with the settings struct. Without it every setting is refused |
| `internal/redact/settings.go` | `MonitorSecretKeys`, if a setting is a credential |
| `internal/redact/monitor_edit.go` | What counts as a change of destination |
| `internal/model/proxy.go` | Whether it can use a proxy |
| `internal/api/agent_protocol.go` | Whether agents can run it |
| `internal/web/monitor_form_data.go`, `monitor_settings_form.go` | Filling and reading the form |
| `internal/web/views` | `TypeLabel` in `helpers.go`, the lists in `monitors.go` and `monitorform.go`, the fields in `monitorform_types.templ` |
| `web/static/monitors.js` | An example target in `TARGET_EXAMPLES` |
| `internal/apidocs/openapi.yaml` | The type and its settings |
| `docs/monitors.md` | What it checks, its settings and an example |

## Checkers

```go
func (c *EchoChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.EchoSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}
	start := time.Now()
	conn, err := monitorDialer(monitor, c.AllowPrivate)(ctx, "tcp", withDefaultPort(monitor.Target, "7"))
	if err != nil {
		return &Result{Status: "down", Message: fmt.Sprintf("connection failed: %v", err)}, nil
	}
	defer closeConnOnCancel(ctx, conn)()
	conn.SetDeadline(start.Add(time.Duration(monitor.Timeout) * time.Second))
	// Send settings.Text and read a bounded reply.
	return &Result{Status: "up", ResponseTime: time.Since(start).Milliseconds()}, nil
}
```

- Dial through `monitorDialer`, which refuses private addresses, or `internal/safenet`.
- The target is hostile: bound every read, and never trust a length it sends.
- A target that fails is a `Result` with status `down` and a message. An `error` means that Asura could not run the check.
- Messages are stored and shown. Leave out credentials and response bodies.

## Notification Channels

Follow `gotify` the same way: `git grep -nil gotify -- internal web/static docs`. Besides the form and `docs/notifications.md`, a channel needs:

- `internal/notifier`: a sender that uses `postJSON`, registered in `notifier.go`. Return `permanent(err)` for a failure that a retry cannot fix. Pass on the delivery ID if the provider accepts one, because an alert can be sent twice.
- `internal/validate`: the list of types in `validate.go` and a `case` in `settings.go`.
- `internal/redact`: `NotificationSecretKeys`, and `notification_destination.go` for where the credential goes.

## Verify

Test against a real local listener: success, refusal, a timeout, and a reply that is malformed, endless or too large. Then create one in the interface, edit it without retyping the credential, and check that it still works.

```sh
go test -race ./internal/checker ./internal/notifier ./internal/validate ./internal/redact ./internal/web/...
```
