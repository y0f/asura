# Changelog

## v4.0.0

A rewrite of Asura, with a new interface, alerts that survive failures and a complete API reference.

![The new dashboard](https://raw.githubusercontent.com/y0f/asura/v4.0.0/assets/webpanel.png)

### Before you upgrade

Version 3 installs upgrade in place, following the [upgrade guide](https://y0f.github.io/asura/upgrade.html).

- **Make a backup.** Version 4 changes the database, so going back to version 3 needs one
- **Expect new alerts.** HTTP monitors without an expected status now fail on 4xx and 5xx

### New

- A new interface that works on phones, with themes, zoom and local times
- Ctrl+K finds any monitor, incident, page or action
- A status page editor that shows monitors as visitors see them
- Maintenance windows and on-call rotations can be edited
- An [API reference](https://y0f.github.io/asura/api.html) with examples, also on your own server at `/api/docs`
- A bill of materials for every binary

### Fixed: alerts

- Alerts are no longer lost in a restart, a crash or an outage of the provider
- A slow or rate-limited channel no longer holds up the others
- One rejected email address no longer blocks the alert for everyone
- An incident that ends during maintenance now sends its recovery alert
- Escalation stops while a monitor is paused
- A spent SLA budget alerts once, not every hour for the rest of the month
- Escalations reach PagerDuty as critical

### Fixed: checks

- Checks stay on time with hundreds of monitors
- 4xx and 5xx no longer count as up when no status is set
- `follow_redirects: false`, custom `Host` headers and domain expiry work
- JSON conditions compare large numbers correctly, and `CNAME` checks fail when there is no such record
- Upside-down monitors no longer turn Asura's own errors into "up"
- Saving a form in the browser keeps what was set through the API
- Heartbeat monitors made in the browser have an interval and a grace period
- Resuming a heartbeat monitor no longer alarms at once
- Agents report within seconds, and one slow check no longer delays the rest

### Fixed: stability and security

- A disconnecting client no longer stops a server that uses PostgreSQL
- Deleting a channel or monitor that is in use no longer breaks the configuration export
- Hostile servers and agents can no longer fill the database
- Form posts from another port of the same host are refused
- Redacted exports no longer return secrets for unexpected values of `redact_secrets`
- Opening an unsubscribe link no longer unsubscribes; mail scanners did that
- Built with Go 1.27.5 and updated dependencies, with no known vulnerabilities
