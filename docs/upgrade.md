---
title: "Upgrade"
description: "Upgrade a self-hosted Asura safely. Back up, install the new version, check the result and see what changed in each release."
permalink: "/upgrade.html"
---

# Upgrade {#upgrade}

An upgrade keeps your configuration and data.

Make a backup first. A new version changes the database when it first starts, and an older version cannot read it afterwards.
{: .warning}

## Steps {#steps}

1. Read [what changed](#versions) in each version after yours. `asura --version` prints yours; in Docker, use `docker compose exec asura ./asura --version`.
2. [Back up](backup.html) the database, `config.yaml` and the encryption key.
3. Install the new version. Monitoring pauses while Asura restarts.

   On a Linux service, from your checkout of the repository:

   ```sh
   git fetch --tags
   git checkout v4.1.3
   sudo bash install.sh
   ```

   With PostgreSQL, do not use the installer, because it installs a build with SQLite only. [Build Asura with PostgreSQL](deployment.html#optional-postgresql-build), replace the binary that the service starts, and restart the service.

   In Docker, first change `ASURA_VERSION` if you set it in `.env`:

   ```sh
   docker compose pull
   docker compose up -d
   ```

   If you build the image from a checkout, as installations up to 4.1.1 did, check out the new version there instead:

   ```sh
   git fetch --tags
   git checkout v4.1.3
   VERSION=v4.1.3 docker compose up -d --build
   ```

4. Check it, then sign in and look at a few monitors.

   ```sh
   curl --fail http://127.0.0.1:8090/api/v1/health
   ```

5. Replace the [agents](api-guide.html#running-an-agent), one at a time.

## With a coding agent {#agent}

The repository has an upgrade skill. Start your agent in the checkout on your server and ask:

```text
Upgrade Asura to the latest release. Follow
https://github.com/y0f/asura/blob/main/.claude/skills/upgrading-asura/SKILL.md
```

It makes a backup, tells you which changes apply, and asks before it restarts Asura.

## Go back {#go-back}

1. Stop Asura and [restore the backup](backup.html#verify-and-restore), but do not start it: the new version would upgrade the database again.
2. Install the old version as above, which starts Asura. For the published Docker image, set it in `.env` first, such as `ASURA_VERSION=4.0.0`.

You lose what Asura recorded after the backup.

## What changed {#versions}

### 4.1.3 {#v4-1-3}

The database changes when 4.1.3 first starts, so make a backup. Existing channels and escalation steps keep alerting for every severity. These changes may need something from you:

| If you | Then |
| --- | --- |
| Set `subscriptions.smtp.tls_mode` | Check it first. With subscriptions on, any value but `none`, `starttls`, `starttls_required`, `smtps` or an empty one now stops the server at startup |
| Handle `incident.created` in a webhook | It can come again for the same incident, with a higher severity |
| Plan daily, weekly or monthly maintenance ahead | It now begins with its first window. Alerts before that are no longer held back |
| Edit ntfy or Matrix channels without being a super administrator | Enter the passwords in their addresses again when you change the server, topic or room |
| Match PagerDuty or Opsgenie alerts by key | Content, certificate and error budget alerts have a new key for each type of event. An alert that was open before the upgrade can get another beside it |
| Run agents | Update them too, for longer WebSocket replies |
| Alert PagerDuty or Opsgenie teams | Warnings no longer arrive as critical. Rules that act only on `critical` or P1 no longer page for them. Escalations still arrive as critical or P1, whatever the severity |
| Report uptime or an SLA | Checks during maintenance no longer count, from the upgrade on. A report over an earlier time contains both |
| Plan daily, weekly or monthly maintenance where the clocks change | It still repeats in UTC. Edit it and enter your time zone to keep its local time |
| Use cron maintenance without a time zone, on a server that is not in UTC | It now also holds back SLA alerts at the server's time. Before, that one check read it in UTC |
| Filter alerts by their text | `incident.resolved` ends with the duration, and `content.changed` has the name of the monitor |
| Ping heartbeats with `?status=down` | That now counts as a failure |
| Read `body` of checks of monitors with `track_changes` | It can be empty when an earlier check holds the same body. Take it from the latest earlier check that has the same `body_hash` and a body. As before, checks by agents and of other monitors have no body |
| Use conditions on the body with the method TRACE or TRACK | Replace them, for example with one on the status code. Asura no longer reads that body, so it counts as empty |
| Saved a CA certificate through the API without mutual TLS | It was ignored and now counts. If it does not belong to the server or is not valid PEM, the monitor goes down, and a configuration export with it may not import. Correct or remove it before you upgrade |
| Use very large regular expressions in conditions, such as nested repeats of thousands | Shorten them: a condition over the limit now fails |
| Delete channels with a script | A channel that is the only one of a monitor gives a 409 |
| Match the text of errors about settings | The texts changed, the codes did not |
| Installed with `install.sh` on Debian 12 or Ubuntu 24.04 | It allows pings for the group `asura` if the system allows them to nobody, and ping monitors that were down recover. If it warns that the range leaves the group out, [change the range](getting-started.html#allow-pings) |
| See startup warnings about unknown keys | Correct or remove them; they never had an effect |
| Scrape metrics | `asura_agent_up` needs a key with `agents.read` |
{: .stacked}

To go back to 4.1.2, [restore the backup](#go-back).

### 4.1.2 {#v4-1-2}

The database and the configuration are the same as in 4.1.1. These changes may need something from you:

| If you | Then |
| --- | --- |
| Run agents | Update them too, or they cannot check domain names with letters such as `ü` |
| Edit monitors without being a super administrator | Enter the saved credentials again when you change the `Host` header, and saved headers and bodies when you add an agent |
| Read a user name or password from the address of an ntfy, Gotify or Matrix channel in the API | It is no longer shown. To remove one, name the setting in `clear_secrets` |
| Have subscribers on a status page that does not list incidents | They no longer get messages. Turn on incidents for the page to send them |
| Load images from your own CSS with functions such as `image-set()` | These are removed. Use the logo or an image in the header HTML |
| Have monthly maintenance on the 29th, 30th or 31st | It now also runs in shorter months, on their last day |
| Compare a header that is sent more than once with `neq` or `not_contains` | The condition now looks at every value, so it can fail where it passed |
| Turn maintenance that is on into a schedule, or back, in a script | The API key now needs `maintenance.toggle` |
| Have maintenance on during the upgrade, with PagerDuty or Opsgenie | Close its alert there by hand |
{: .stacked}

Before you go back to 4.1.1, end maintenance that is on, and write cron expressions such as `9-17/2` in full: 4.1.1 never runs them.

### 4.1 {#v4-1}

The database and the configuration are the same as in 4.0. These changes may need something from you:

| If you | Then |
| --- | --- |
| Have your own CSS on a status page | Services and incidents are now table rows, `status-history` is the list of days with problems, and some classes and variables are gone. Compare your CSS with the [classes you can use](status-pages.html#custom-css) |
| Sort monitors by `status` in the API | Problems now come first: down, degraded, pending, up, then paused. The order used to be alphabetical |
{: .stacked}

### 4.0 {#v4}

The [changelog](https://github.com/y0f/asura/blob/main/CHANGELOG.md) lists what is new since 3.0. These changes may need something from you:

| If you | Then |
| --- | --- |
| Have HTTP monitors without an expected status | They now fail on 4xx and 5xx. Set `expected_status` where such a reply is normal |
| Compare a `json_path` number of a million or more or below 0.0001, or extract one in a multi-step monitor | Asura now reads `1234567`, not `1.234567e+06`. Change a condition that expects the latter |
| Have a DNS monitor for a `CNAME` record | It now fails if there is none. It used to pass if the name had an address |
| Set a custom `Host` header on an `http://` monitor that uses an HTTP proxy | It now fails, where Asura used to ignore the header. Remove the header, or use `https://` |
| Set `request_log_retention_days` to `0` or less | Asura does not start. Use `1` or more |
| Run on a small machine, without setting `monitor.workers` | Up to 50 checks run at once, instead of 10. Set a lower number if that is too many |
| Have a `$` in `config.yaml` | Asura now keeps `$name` when no such variable exists, and reads `$$` as one `$`. Check passwords and `encryption_key`: with a different key, Asura cannot read your saved credentials |
| Open Asura over plain HTTP, through a proxy on a port other than 80 | Set `external_url` to the address in your browser. Without it, signing in can fail with "Forbidden" |
| Use the API in scripts | Tell errors apart by `code`, not by their text. An empty list is `[]`, not `null`. A body that is too large gets 413 and a feature that is off 503 |
| Receive webhooks | An alert can arrive twice. Ignore an `X-Asura-Delivery` you have seen |
{: .stacked}
