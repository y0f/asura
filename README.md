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

Benchmarked with **1,000+ monitors on a $5/month VPS**.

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
