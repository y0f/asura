<p align="center">
  <img src="docs/assets/logo.png" alt="Asura" width="420">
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
  <a href="https://github.com/y0f/asura/releases/latest"><img src="https://img.shields.io/github/v/release/y0f/asura?sort=semver&amp;color=2563eb" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-2563eb.svg" alt="MIT license"></a>
</p>

![The dashboard: monitor health, response times and open incidents](assets/webpanel.png)

- **Monitoring:** [19 kinds of check](https://y0f.github.io/asura/monitors.html), from HTTP, DNS and TLS to
  databases, containers and heartbeats, with assertions and remote probes.
- **Alerts:** [13 channels](https://y0f.github.io/asura/notifications.html) with per-monitor routing, escalation and
  on-call rotations.
- **Status pages:** your logo, colours and CSS, with incident updates, RSS, email subscriptions and an optional password.
- **Access:** [roles](https://y0f.github.io/asura/access-control.html) limited by action, monitor and group, and
  two-factor sign-in.
- **Reports:** monthly SLA, error budgets and response-time percentiles.
- **API:** everything in the interface, behind the same permissions, with an [OpenAPI document](https://y0f.github.io/asura/api.html).

It stores everything in SQLite, or in
[PostgreSQL](https://y0f.github.io/asura/deployment.html#optional-postgresql-build) if you prefer, and needs no other services.

The web interface is optional. [Run Asura headless](https://y0f.github.io/asura/deployment.html#api-only) and manage
everything through the API, from your own scripts or your own interface.

## Why Asura?

Benchmarked with **1,000+ monitors on a $5/month VPS**.

| Aspect | Asura | [Uptime Kuma 2.5.9](https://github.com/louislam/uptime-kuma/releases/tag/2.5.9) |
|---|---|---|
| **Install** | A single binary, Docker container or Linux service. | [Docker or Node.js/npm setup.](https://github.com/louislam/uptime-kuma/blob/2.5.9/README.md) |
| **Database** | SQLite built in; PostgreSQL available as an optional build. | [SQLite or MariaDB.](https://github.com/louislam/uptime-kuma/blob/2.5.9/server/database.js) |
| **Runtime** | Embedded web interface and assets; no Node runtime or separate frontend server. | [Node.js server with a built Vue interface.](https://github.com/louislam/uptime-kuma/blob/2.5.9/package.json) |
| **Team access** | Roles scoped by action, monitor and group. | [Single-admin setup; no scoped team roles.](https://github.com/louislam/uptime-kuma/blob/2.5.9/server/server.js#L650-L679) |
| **API** | REST API and web interface share the same scoped access controls. | [Internal Socket.IO management; HTTP push, status and metrics endpoints.](https://github.com/louislam/uptime-kuma/wiki/Internal-API) |
| **Scale** | Configurable check concurrency and distributed probes. | Server-run checks, [Globalping probes](https://github.com/louislam/uptime-kuma/blob/2.5.9/server/monitor-types/globalping.js) and push monitors. |

## Quick start

With Docker:

```sh
git clone https://github.com/y0f/asura.git
cd asura
cp config.docker.example.yaml config.yaml
docker compose build
docker compose run --rm --no-deps asura --setup
```

The last command prints an API key, its hash and an encryption key. Save the
hash and the encryption key in `.env`, and keep a copy of the encryption key
somewhere else:

```dotenv
ASURA_ADMIN_KEY_HASH=your_generated_hash
ASURA_ENCRYPTION_KEY=your_generated_encryption_key
```

```sh
docker compose up -d
```

Open <http://localhost:8090> and sign in with the API key. The
[deployment guide](https://y0f.github.io/asura/deployment.html) covers HTTPS and public access, and
[getting started](https://y0f.github.io/asura/getting-started.html) covers Linux services and release binaries.

## Screenshots

![A monitor: response times, availability history and SLA](assets/monitorview.png)

![A public status page: grouped services and 90 days of availability](assets/statuspage.png)

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) explains how to build and test Asura, and the
[architecture guide](https://y0f.github.io/asura/architecture.html) how it works. Report vulnerabilities as described
in [SECURITY.md](SECURITY.md).

[MIT](LICENSE) &copy; 2025-2026 [hu.ci](https://hu.ci)
