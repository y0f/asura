# Changelog

## Unreleased

### Added

- Set a minimum severity for each escalation step. Steps below the threshold skip the alert and keep the policy on schedule.
- Choose a minimum severity for each notification channel to keep warnings in incident history without paging the on-call team.

### Fixed

- A worsening incident alerts channels again, even if someone acknowledged the earlier warning.
- Anomaly detection drops the usual response time when the last seven days have fewer than 30 successful checks. Before, a monitor whose checks all became slower could stay degraded

### Security

- Changing the server or topic of an ntfy channel, or the room of a Matrix channel, needs the passwords in its addresses again, except for super admins. Before, someone who may edit the channel could have a hidden password sent to a server of their own

## v4.1.2

Security fixes for monitors, notifications and status pages, and more reliable conditions and maintenance.

The database and the configuration are the same as in 4.1.1. Read [what changed](https://y0f.github.io/asura/upgrade.html#v4-1-2) before you upgrade, and update your agents too.

### Changed

- Docker Compose installs the published image, so it no longer needs a clone or a build
- Monthly maintenance that starts on the 29th, 30th or 31st now also runs in shorter months, on their last day
- PagerDuty and Opsgenie close the alert about maintenance when it ends, and give it their lowest severity. Deleting a maintenance window that is on, or its last monitor, also ends it

### Security

- Changing the `Host` header of an HTTP or WebSocket monitor needs the saved credentials again, except for super admins
- Giving a monitor another agent needs its saved headers, bodies, extraction rules and private URL again, except for super admins
- User names and passwords in the addresses of ntfy, Gotify and Matrix channels are no longer shown
- A proxy keeps its saved password only when its host stays exactly the same, apart from the capitals A to Z
- Subscribers no longer hear of incidents on a status page that does not list them, and such a page takes no subscriptions
- Another site can no longer subscribe with a visitor's access to a protected status page
- Upgrading from a version without agent assignments no longer assigns an agent to a monitor whose settings hold the same request field twice
- Deleting a channel no longer names escalation policies and on-call rotations that you may not see
- Deleting a monitor's history stops when the monitor moves to a group that you may not change
- Custom CSS can no longer load images with functions such as `image-set()`, or with an escaped `url()` in the header HTML
- `--hash-key -` asks for the API key, so that other users of the machine cannot read it from the command
- `--setup-totp` no longer passes its secret to `qrencode` in the command, where other users of the machine could read it
- Maintenance with a cron expression and a very long window no longer delays checks
- A very long `json_path` no longer uses a lot of memory

### Fixed

- Conditions on a response header look at every value when the header is sent more than once, such as `Set-Cookie`
- A `json_path` condition can compare with `null`
- `cert_expiry` no longer counts a certificate that expired less than a day ago as having 0 days left
- Domain names with letters such as `ü` work for every type of monitor that checks a host, not only for URLs
- With an HTTP proxy, such a domain name no longer skips the check for private addresses
- Cron expressions accept a range with a step, such as `9-17/2`
- Maintenance with a cron expression lasts exactly as long as its window, also when that is less than a minute
- Turning maintenance that is on into a schedule, or back, needs the permission to switch it on and off
- The SLA report no longer rounds uptime up to its target, and shows a target such as 99.999% in full
- Opsgenie messages stay within its limit of 130 characters
- Names and causes can no longer mention people or hide links in Google Chat
- Acknowledging an incident no longer sends PagerDuty an empty severity

## v4.1.1

A calmer interface, a new logo and new documentation.

If a status page has its own CSS, read [what changed](https://y0f.github.io/asura/upgrade.html#v4-1) before you upgrade.

### New

- A flat design in which only problems have a colour, with a new logo and typeface
- The dashboard is a table with 25 monitors a page, 24-hour uptime and a response time line. Open incidents come first
- The monitor page marks incidents and the response time limit in the chart, and lists uptime by month and day
- Status pages show uptime over 7, 30 and 90 days and the days with problems, in place of the 90 bars
- Incidents can be filtered by monitor
- The [documentation](https://y0f.github.io/asura/) has a new design with search, also for the API reference
- The [classes for your own CSS](https://y0f.github.io/asura/status-pages.html#custom-css) on status pages are documented

### Changed

- Services and incidents on status pages are now tables
- The sidebar is always docked; the floating one is gone
- Response times are always in milliseconds, such as 1,250 ms

### Fixed

- Sorting monitors by status puts those that are down first, not those that are degraded
- Ticked boxes and the selected search result are visible in high contrast mode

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
