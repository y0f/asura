<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/wordmark-dark.svg">
    <img src="docs/assets/wordmark.svg" alt="Asura" width="208" height="64">
  </picture>
</p>
<p align="center">
  Self-hosted uptime monitoring and status pages, in one Go binary.
</p>
<p align="center">
  <a href="https://y0f.github.io/asura/">Documentation</a> &middot;
  <a href="https://y0f.github.io/asura/getting-started.html">Install</a> &middot;
  <a href="https://y0f.github.io/asura/api.html">API reference</a> &middot;
  <a href="https://github.com/y0f/asura/releases">Releases</a>
</p>
<p align="center">
  <a href="https://github.com/y0f/asura/actions/workflows/ci.yml"><img src="https://github.com/y0f/asura/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI status"></a>
  <a href="https://github.com/y0f/asura/releases/latest"><img src="https://img.shields.io/github/v/release/y0f/asura?sort=semver&amp;color=1456d8" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-1456d8.svg" alt="MIT license"></a>
  <a href="https://github.com/y0f/asura/issues"><img src="https://img.shields.io/badge/contributions-welcome-brightgreen.svg?style=flat" alt="Contributions welcome"></a>
</p>

![The dashboard: monitor health, response times and open incidents](assets/webpanel.png)

## How it works

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/readme/how-it-works-dark.svg">
    <img src="assets/readme/how-it-works.svg" alt="Checks and remote agents produce results, which are saved in SQLite or PostgreSQL. When checks keep failing, an incident opens and sends alerts. Status pages, the dashboard and the API read the saved results.">
  </picture>
</p>

Asura checks each monitor on its own schedule. [Agents](https://y0f.github.io/asura/monitors.html#agents) can check it
from other locations too, and report back to the server. An incident opens after a number of failures that you set, and
closes when the checks pass again.

Monitors, results and incidents are stored in SQLite, with no other services to run. PostgreSQL is available as a
[separate build](https://y0f.github.io/asura/deployment.html#optional-postgresql-build).

## Features

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/readme/check-types-dark.svg">
    <img src="assets/readme/check-types.svg" alt="The check types. Web: HTTP, multi-step HTTP, WebSocket and gRPC. Network: ICMP, TCP, UDP and DNS. Services: PostgreSQL, Redis, MQTT, SMTP and SSH. Expiry: TLS certificates and domains. On the server: Docker containers and commands. Reported: heartbeats and manual status.">
  </picture>
</p>

- **Checks:** [19 types](https://y0f.github.io/asura/monitors.html), with
  [assertions](https://y0f.github.io/asura/monitors.html#assertions) on the response.
- **Alerts:** [13 channels](https://y0f.github.io/asura/notifications.html) with per-monitor routing, reminders and
  [escalation policies](https://y0f.github.io/asura/escalation-policies.html).
- **Status pages:** [your logo and CSS](https://y0f.github.io/asura/status-pages.html), incident history, RSS, email and
  webhook subscriptions, and an optional password.
- **Access:** [roles](https://y0f.github.io/asura/access-control.html) limited by action, monitor and group, and
  two-factor sign-in.
- **Reports:** [monthly SLA](https://y0f.github.io/asura/sla.html) and error budgets, and response-time percentiles for
  each monitor.
- **API:** the web interface is optional. [Turn it off](https://y0f.github.io/asura/deployment.html#api-only) and manage
  monitors, alerts and status pages through the [API](https://y0f.github.io/asura/api.html).

## Why Asura?

| Aspect | Asura | [Uptime Kuma 2.5.9](https://github.com/louislam/uptime-kuma/releases/tag/2.5.9) |
|---|---|---|
| **Install** | A single binary, Docker container or Linux service. | [Docker or Node.js/npm setup.](https://github.com/louislam/uptime-kuma/blob/2.5.9/README.md) |
| **Database** | SQLite built in; PostgreSQL available as an optional build. | [SQLite or MariaDB.](https://github.com/louislam/uptime-kuma/blob/2.5.9/server/database.js) |
| **Runtime** | Embedded web interface and assets; no Node runtime or separate frontend server. | [Node.js server with a built Vue interface.](https://github.com/louislam/uptime-kuma/blob/2.5.9/package.json) |
| **Team access** | Roles scoped by action, monitor and group. | [Single-admin setup; no scoped team roles.](https://github.com/louislam/uptime-kuma/blob/2.5.9/server/server.js#L705-L735) |
| **API** | REST API and web interface share the same scoped access controls. | [Socket.IO for management; HTTP endpoints for push, badges, status pages and metrics.](https://github.com/louislam/uptime-kuma/blob/2.5.9/server/routers/api-router.js) |
| **Scale** | Configurable check concurrency and distributed probes. | Server-run checks, [Globalping probes](https://github.com/louislam/uptime-kuma/blob/2.5.9/server/monitor-types/globalping.js) and push monitors. |

## Quick start

With Docker:

```sh
mkdir asura && cd asura
curl -fsSLO https://raw.githubusercontent.com/y0f/asura/main/docker-compose.yml
curl -fsSLo config.yaml https://raw.githubusercontent.com/y0f/asura/main/config.docker.example.yaml
docker compose run --rm --no-deps asura --setup
```

The last command prints an API key, its hash and an encryption key. Put the hash and the encryption key in a file named
`.env`, and keep a copy of the encryption key somewhere else:

```dotenv
ASURA_ADMIN_KEY_HASH=your_generated_hash
ASURA_ENCRYPTION_KEY=your_generated_encryption_key
```

```sh
docker compose up -d
```

Open <http://localhost:8090> and sign in with the API key. [Getting started](https://y0f.github.io/asura/getting-started.html)
also covers Linux services and release binaries. Set up [HTTPS](https://y0f.github.io/asura/deployment.html) before you
open Asura to other computers.

## Screenshots

![A monitor: uptime, response times with incidents and the limit, and SLA](assets/monitorview.png)

![A public status page: grouped services with their uptime, recent incidents and uptime history](assets/statuspage.png)

## Documentation

| To | Read |
|---|---|
| Watch a website, server, database or cron job | [Monitors](https://y0f.github.io/asura/monitors.html) |
| Send alerts by email, chat, pager or webhook | [Notifications](https://y0f.github.io/asura/notifications.html) |
| Give your team limited access | [Access control](https://y0f.github.io/asura/access-control.html) |
| Look up a setting | [Configuration](https://y0f.github.io/asura/configuration.html) |
| Script Asura | [API guide](https://y0f.github.io/asura/api-guide.html) |
| Protect your data | [Backup and restore](https://y0f.github.io/asura/backup.html) |
| Install a new version | [Upgrade](https://y0f.github.io/asura/upgrade.html) |

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) explains how to build and test Asura, and the
[architecture guide](https://y0f.github.io/asura/architecture.html) how it works. Report vulnerabilities as described
in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) &copy; 2025-2026 [Jonathan (y0f)](https://github.com/y0f)
