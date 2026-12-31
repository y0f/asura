---
title: "Notifications"
description: "Send Asura uptime alerts through email, webhooks and messaging services. Configure notification channels, event filters and delivery settings."
permalink: "/notifications.html"
---

# Notifications {#notifications}

A channel is a place Asura sends alerts to, such as a mailbox or a chat room. Add one under **Notifications** and test it.

## Choose what a channel receives {#events}

A channel receives every event unless you select some:

| Event | When |
| --- | --- |
| `incident.created` | A monitor is down or degraded, or an incident [gets worse](#severity) |
| `incident.acknowledged` | Someone acknowledged the incident |
| `incident.resolved` | The incident is over |
| `incident.reminder` | Nobody has acknowledged the incident yet. Needs the monitor's `resend_interval` |
| `incident.escalated` | A step of an [escalation policy](escalation-policies.html) |
| `content.changed` | A response changed. Needs the monitor's `track_changes` |
| `cert.changed` | A certificate changed, as seen from one location |
| `sla.breach` | An [error budget](sla.html#error-budget) is spent or nearly so |
| `maintenance.started`, `maintenance.ended` | Someone switched a maintenance window on or off, created one that is on, or deleted one that was on |

During [maintenance](monitors.html#maintenance), nothing is sent about incidents, except that one announced earlier is resolved.

## Minimum severity {#minimum-severity}

Under **Notifications**, edit a channel and set **Minimum severity**. The levels from lowest to highest are `warning` (the default), `minor`, `major` and `critical`. The setting only changes delivery. All incidents stay in [history](monitors.html#incident-severity).

For example, set team chat to `warning` and a pager to `critical`. When anomaly detection or a **Degrade only** condition opens a warning, only chat receives it. If the monitor goes down, both receive the critical alert. Both receive the resolution even if someone lowers the severity first.

Opening alerts and reminders use the current severity. Acknowledgements and resolutions use the highest severity announced. Other events, such as certificate changes, have no severity. [Escalation steps](escalation-policies.html#minimum-severity) have their own severity thresholds and channels.

To change only the threshold through the API, send `{"min_severity":"critical"}` to `PUT /api/v1/notifications/{id}`.

## When an incident gets worse {#severity}

If a degraded monitor goes down, Asura sends another `incident.created` alert with the same incident ID and the new severity. The same rule applies when you raise the severity by hand. Only a severity above the highest one already announced triggers another alert.

Acknowledging a warning stops reminders and escalation. If the incident gets worse, Asura still sends the alert to eligible channels. Status page subscribers receive only one opening alert.

Asura uses the same [PagerDuty](#pagerduty) deduplication key throughout an incident. If PagerDuty received the warning and the incident is acknowledged, [PagerDuty may not page you again](https://docs.pagerduty.com/incident-management/notifications/notification-troubleshooting/expected-notification-behavior) when it becomes critical. For a `critical`-only PagerDuty channel that skipped the warning, the upgrade is the first trigger.

During maintenance, Asura holds the alert until the window ends. If the incident resolves or returns to a severity already announced, it drops the pending alert.

## Choose channels for a monitor {#per-monitor-routing}

A monitor alerts every enabled channel, or only the ones you select on it (`notification_channel_ids` in the API). Escalation steps use their own routing.

You cannot delete the only channel selected on a monitor, because without a selection the monitor would alert every channel. Select another channel on it first, or clear the selection if every channel may be alerted.

If a channel received an alert for an incident, including an escalation, its minimum severity no longer blocks acknowledgements or the resolution for that incident. The monitor's channel selection and the channel's event filter still apply.

## Channel settings {#channels}

In the API, these go in `settings` next to the channel's `name` and `type`:

| Channel | `type` |
| --- | --- |
| [Email](#email-smtp) | `email` |
| [Webhook](#webhook) | `webhook` |
| [Slack](#slack) | `slack` |
| [Discord](#discord) | `discord` |
| [Microsoft Teams](#microsoft-teams) | `teams` |
| [Google Chat](#google-chat) | `googlechat` |
| [Telegram](#telegram) | `telegram` |
| [Matrix](#matrix) | `matrix` |
| [ntfy](#ntfy) | `ntfy` |
| [Gotify](#gotify) | `gotify` |
| [Pushover](#pushover) | `pushover` |
| [PagerDuty](#pagerduty) | `pagerduty` |
| [Opsgenie](#opsgenie) | `opsgenie` |

An address on a private network is refused unless [`allow_private_targets`](configuration.html#monitor-settings) is on.

### Email {#email-smtp}

```json
{
  "host": "smtp.example.com",
  "port": 587,
  "username": "alerts@example.com",
  "password": "secret",
  "from": "alerts@example.com",
  "to": ["ops@example.com"],
  "tls_mode": "starttls_required"
}
```

`cc` and `bcc` are lists like `to`. All three together hold at most 1,000 addresses.

| `tls_mode` | Encryption |
| --- | --- |
| `starttls` | STARTTLS if the server offers it, otherwise **none**. The default |
| `starttls_required` | STARTTLS, or the mail is not sent |
| `smtps` | TLS from the start, usually on port 465 |
| `none` | None |

For a mail server on a private address, list its name in [`private_smtp_hosts`](configuration.html#monitor-settings).

### Webhook {#webhook}

```json
{"url": "https://example.com/hook", "secret": "a-long-random-string"}
```

Asura posts JSON like this, leaving out what does not apply:

```json
{
  "event_type": "incident.created",
  "incident": {"id": 12, "monitor_id": 3, "status": "open"},
  "monitor": {"id": 3, "name": "Checkout API"},
  "delivery_id": "9f2c...",
  "occurred_at": "2026-01-15T14:22:00Z",
  "url": "https://monitor.example.com/incidents/12"
}
```

`incident` and `monitor` hold more fields than shown. `url` needs an [`external_url`](#links). `note` appears when an alert is [late](#delivery-and-shutdown).

The URL must answer with a 2xx status itself: redirects are not followed.

#### Check the signature {#webhook-signing}

With a `secret`, the `X-Asura-Signature` header is `sha256=` and the hex HMAC-SHA256 of the body. Compare it before you parse the body:

```python
import hashlib, hmac

def is_from_asura(body: bytes, header: str, secret: str) -> bool:
    digest = hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
    return hmac.compare_digest("sha256=" + digest, header)
```

#### Ignore repeats {#webhook-repeats}

A webhook can arrive twice. Remember the `X-Asura-Delivery` header, which equals `delivery_id`, and ignore one you have seen.

### Slack {#slack}

```json
{"webhook_url": "https://hooks.slack.com/services/...", "channel": "#alerts"}
```

`channel` is optional.

### Discord {#discord}

```json
{"webhook_url": "https://discord.com/api/webhooks/..."}
```

### Microsoft Teams {#microsoft-teams}

```json
{"webhook_url": "https://example.webhook.office.com/..."}
```

### Google Chat {#google-chat}

```json
{"webhook_url": "https://chat.googleapis.com/v1/spaces/..."}
```

### Telegram {#telegram}

```json
{"bot_token": "123456:ABC-DEF...", "chat_id": "-1001234567890"}
```

### Matrix {#matrix}

```json
{"homeserver": "https://matrix.example.com", "access_token": "syt_...", "room_id": "!room:example.com"}
```

### ntfy {#ntfy}

```json
{"topic": "my-alerts", "server_url": "https://ntfy.sh", "priority": 4, "tags": "warning"}
```

Only `topic` is required. `priority` goes from 1 to 5, and `click_url` sets the link to open instead of the [one to Asura](#links).

### Gotify {#gotify}

```json
{"server_url": "https://gotify.example.com", "app_token": "secret", "priority": 5}
```

### Pushover {#pushover}

```json
{"user_key": "your-user-key", "app_token": "your-app-token", "priority": 0, "sound": "pushover"}
```

`priority` goes from -2 to 2; `0` picks one to suit the event. `sound` and `device` are optional.

### PagerDuty {#pagerduty}

```json
{"routing_key": "your-events-api-v2-key"}
```

An incident triggers, acknowledges and resolves one PagerDuty alert. Its severity follows the incident: `critical` stays `critical`, `major` becomes `error`, and `minor` and `warning` become `warning`. An [escalation](escalation-policies.html) is always `critical`. A higher severity later raises the open alert, but a lower one does not lower it.

A maintenance window that you switch on and off triggers and resolves one too, with severity `info`. Other alerts about a monitor open one for each event, and for each level of an error budget. Resolve those yourself.

### Opsgenie {#opsgenie}

```json
{"api_key": "your-api-key", "region": "eu"}
```

Leave out `region` outside the EU. An incident creates, acknowledges and closes one Opsgenie alert. Its priority follows the incident: `critical` is `P1`, `major` is `P2`, and `minor` and `warning` are `P3`. An [escalation](escalation-policies.html) is always `P1`. A higher severity later raises the open alert, but a lower one does not lower it.

A maintenance window that you switch on and off creates and closes one too, with priority `P5`. Other alerts about a monitor open one for each event, and for each level of an error budget. Close those yourself. The alert's message stops at Opsgenie's limit of 130 characters; its description has the full text.

## Links to Asura {#links}

Once you set [`external_url`](configuration.html#server-settings) to the public address of Asura, alerts link to their incident, or to the monitor if there is no incident. Alerts about maintenance and test messages have no link. With the default address there are no links, because it often works only on the server itself. Without the [web interface](deployment.html#api-only) there are none either, because it has the pages.

Whoever opens a link signs in first, with a key that may read the incident or monitor. The service that delivers the alert sees the address of your server.

## What alerts leave out {#diagnostic-data-in-deliveries}

Alerts say that a check failed, but not why: errors, response bodies and settings can hold private data. Look at the monitor in Asura for those.

## Delivery {#delivery-and-shutdown}

Alerts are saved before they are sent, so a restart or a long outage does not lose them.

- **Failures are retried** with growing pauses of up to 5 minutes, or as long as the receiver asks, up to an hour. Asura gives up after 24 hours, or 6 for status page subscribers.
- **Rejections are final.** Asura does not retry a redirect, a permanent mail error, or an HTTP error below 500 other than 408, 425 and 429.
- **Order is kept for each incident and maintenance window.** A recipient gets one alert at a time. Of the alerts that wait, the one with the fewest attempts goes first, but never before an earlier one about the same incident or window. A failing recipient holds up nobody else.
- **Late alerts say so.** After 5 minutes they carry a note such as "delayed 2h0m, since resolved". Reminders and escalations of an acknowledged or resolved incident are dropped.
- **An alert can arrive twice**, when Asura is interrupted while sending it.

Correcting a channel also fixes the alerts that wait for it. Deleting or disabling it discards them.

## History {#notification-history}

**Notification history** shows whether each alert was sent or failed. The `asura_notifications_dropped_total` metric counts the ones Asura gave up on.
