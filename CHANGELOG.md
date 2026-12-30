# Changelog

## v4.1.3

Alerts by severity, planned maintenance that no longer counts against your uptime, and agents that run as a service. With faster dashboards, and fixes for alerts that got lost or came at the wrong time.

This version changes the database when it first starts, so back it up before you upgrade. Read [what changed](https://y0f.github.io/asura/upgrade.html#v4-1-3) first, and update your agents too.

Thanks to [@chrismeller](https://github.com/chrismeller), who [suggested alerts by severity](https://github.com/y0f/asura/issues/145) and found that an incident that got worse alerted nobody.

### Added

- Choose a minimum severity for each notification channel. Warnings stay in the incident history without paging the on-call team
- Set a minimum severity for each escalation step. A step skips the alert of an incident below it, and the policy keeps its schedule
- Show planned maintenance on status pages, from 24 hours before it starts. You choose it for each maintenance window
- Check again soon after a failure with a retry interval, so an alert that needs several failures comes within a minute or so instead of after several intervals. Checks by agents keep the normal interval
- Give daily, weekly, monthly and cron maintenance a time zone. It then keeps its time of day when the clocks change
- Change the severity of an incident on its page
- Alerts link to their incident when `external_url` is set, and say how long it lasted when it is over
- Replace a lost or leaked agent token or ping URL without deleting the agent or monitor, and edit the name and location of an agent
- Run an agent as a systemd service, with the new release file `asura-agent.service`. The agents page also shows the command for arm64
- A heartbeat job can report that it failed: add `/fail` to its ping URL
- See and remove the subscribers of a status page on its edit page
- HTTP monitors can trust a private CA without a client certificate
- Open long messages and content changes in place
- Search incidents through the API with `q`
- The `asura_agent_up` metric tells whether each agent is online
- Asura warns at startup about configuration keys that it does not know

### Changed

- Checks during maintenance no longer count in uptime and SLA. History from before the upgrade stays as it is
- PagerDuty and Opsgenie get the severity of the incident, so a warning no longer arrives as critical. Escalations still do
- Dashboards, status pages and reports load faster, most of all on PostgreSQL and with a long history
- A burst of alerts reaches a channel sooner, and a busy public status page no longer holds up checks
- Monitors that track changes store an unchanged page once, so the database grows much more slowly
- Errors about settings name the field
- The nginx and Caddy examples compress pages for visitors who are not signed in

### Security

- Changing the server or topic of an ntfy channel, or the room of a Matrix channel, needs the passwords in its addresses again, except for super admins. Before, someone who may edit the channel could have a hidden password sent to a server of their own
- Only a super admin can change the address of a proxy while monitors with saved credentials use it
- The response to a TRACE request is no longer kept, because it repeats the credentials that Asura sent
- Conditions that take long to evaluate no longer delay other monitors
- A subscriber's webhook that never answers no longer delays the other subscribers

### Fixed

- An incident that gets worse alerts channels again, even if someone acknowledged the earlier warning
- An incident whose severity you lower after its alert stays lowered, so it no longer pages through an escalation step for a higher severity
- `install.sh` lets Asura send pings on systems that allow it to nobody, such as Debian 12 and Ubuntu 24.04. Ping monitors were always down there
- Deleting a channel is refused while a monitor alerts only that channel. Before, the monitor then alerted every channel
- Email with many recipients, or a long subject or name in a script such as Chinese, no longer has lines that mail servers refuse
- PagerDuty and Opsgenie open separate alerts for the content, the certificate and each error budget level of a monitor. Before, one that was still open hid the others
- With an agent, an outage that makes checks run into a long timeout reaches the failure threshold
- Cron maintenance holds back SLA alerts at the server's time, like other alerts. Before, it did so in UTC
- Daily, weekly and monthly maintenance no longer applies before its first window, and the list shows when that is
- Anomaly detection drops the usual response time when the last seven days have fewer than 30 successful checks. Before, a monitor whose checks all became slower could stay degraded
- WebSocket monitors accept a reply of up to 1 MiB instead of 32 KiB
- A mistyped `subscriptions.smtp.tls_mode` stops the server at startup. Before, it allowed mail to subscribers without encryption
- A new monitor starts with the defaults from the configuration
- Status pages offer email updates only when a mail server is set
- Alerts about changed content name the monitor instead of its number
- Underscores and asterisks inside names stay as they are in descriptions
- The dashboard and the page of a monitor fit on a phone
- The event stream opens at once behind a proxy that holds back empty responses, such as Caddy 2.6
- Forms read `1e1`, which browsers accept in a number field, as 10 instead of 0
- Searching for a backslash finds it on PostgreSQL too, and the monitor search in the API accepts 255 characters in every script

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
