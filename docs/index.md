---
title: "Self-hosted uptime monitoring and status pages"
description: "Open-source uptime monitoring with alerts, incident tracking, SLA reports and public status pages. Self-host Asura as a single Go binary."
permalink: "/"
layout: home
---

<div class="hero" markdown="1">
<div markdown="1">

# Uptime monitoring that runs on your own server {#self-hosted-uptime-monitoring-for-websites-apis-and-network-services}

Asura checks your websites, APIs and network services, alerts you when one fails, and publishes status pages. It is one Go binary that keeps its data in SQLite and needs no other services.

[Get started](getting-started.html)
[View the source](https://github.com/y0f/asura)
{: .actions}

</div>
<div class="install" markdown="1">

Install it with Docker Compose:

```sh
mkdir asura && cd asura
curl -fsSLO https://raw.githubusercontent.com/y0f/asura/main/docker-compose.yml
curl -fsSLo config.yaml https://raw.githubusercontent.com/y0f/asura/main/config.docker.example.yaml
docker compose run --rm --no-deps asura --setup
```

Then [save the keys it prints and start it](getting-started.html#docker-compose), or install it as a [Linux service](getting-started.html#linux-service).

</div>
</div>

![The Asura dashboard, with the status of each monitor and the open incidents]({{ '/assets/dashboard.png' | relative_url }}){: .screenshot width="1360" height="1040"}

## What it does {#what-it-does}

Monitoring
: [19 types of monitor](monitors.html), from HTTP, DNS and TLS to databases, containers and cron jobs. [Agents](monitors.html#agents) check from other locations.

Alerting
: [13 kinds of channel](notifications.html), including email, Slack, PagerDuty and webhooks. Alerts are saved before they are sent and retried when delivery fails.

Incidents
: Opened after repeated failures and resolved on recovery, with [escalation](escalation-policies.html) while nobody responds and [maintenance windows](monitors.html#maintenance) for planned work.

Status pages
: [Public pages](status-pages.html) with your own logo and CSS, an optional password, email and webhook subscriptions, and RSS.

SLA reports
: [Monthly uptime](sla.html) against a target, with the error budget that is left.

Access control
: [Roles](access-control.html) limited by action, monitor and group, two-factor sign-in and an audit log.

API
: [Everything the interface manages](api.html), with the same permissions. You can also [turn the interface off](deployment.html#api-only).

## Guides {#start-with-a-guide}

[Getting started](getting-started.html)
: Install Asura and create your first monitor

[Deployment](deployment.html)
: Serve it over HTTPS, behind Caddy or nginx

[Monitors](monitors.html)
: Watch a website, server, database or cron job

[Status pages](status-pages.html)
: Show your users what is up

[SLA reports](sla.html)
: Report uptime against a target

[Notifications](notifications.html)
: Get alerts by email, chat, pager or webhook

[Escalation policies](escalation-policies.html)
: Alert more people when nobody responds

[Access control](access-control.html)
: Give your team limited access

[Backup and restore](backup.html)
: Protect your data

[Upgrade](upgrade.html)
: Install a new version

## Reference {#configure-and-integrate}

[Configuration](configuration.html)
: Every setting in `config.yaml`

[API guide](api-guide.html)
: Credentials, agents, badges and metrics

[API reference](api.html)
: Every endpoint, with examples and an OpenAPI document

[Architecture](architecture.html)
: How Asura works inside
