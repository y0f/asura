---
title: "Getting started"
description: "Install Asura, create your first uptime monitor and configure alerts. Start with Docker Compose, a Linux service or a source build."
permalink: "/getting-started.html"
---

# Getting started {#getting-started}

Install Asura with [Docker Compose](#docker-compose), as a [Linux service](#linux-service) or [from source](#build-and-run-locally), then [create your first monitor](#create-your-first-monitor).

## Docker Compose {#docker-compose}

```sh
mkdir asura && cd asura
curl -fsSLO https://raw.githubusercontent.com/y0f/asura/main/docker-compose.yml
curl -fsSLo config.yaml https://raw.githubusercontent.com/y0f/asura/main/config.docker.example.yaml
docker compose run --rm --no-deps asura --setup
```

The last command prints three values. Put the hash and the encryption key in a file named `.env`:

```sh
ASURA_ADMIN_KEY_HASH=your_generated_hash
ASURA_ENCRYPTION_KEY=your_generated_encryption_key
```

Save the API key: you sign in with it.

Keep a copy of the encryption key somewhere else. Without it, a backup cannot recover your stored credentials.
{: .warning}

Then start Asura:

```sh
docker compose up -d
```

Open <http://localhost:8090> and sign in with the API key.

- If the page does not open, read `docker compose logs asura`.
- If the browser refuses the session cookie over plain HTTP, set `auth.session.cookie_secure: false` in `config.yaml` until you have [HTTPS](deployment.html).

Only this computer can reach port 8090. The database is in the `asura-data` volume. `docker compose down` keeps it, and `docker compose down --volumes` deletes it.

This installs the latest release. To choose one yourself, add a line such as `ASURA_VERSION=4.1.1` to `.env`.

## Linux service {#linux-service}

The installer needs Ubuntu or Debian with systemd, on amd64 or arm64.

```sh
git clone https://github.com/y0f/asura.git
cd asura
sudo bash install.sh
```

It builds Asura, creates a service account and starts the service. A first installation prints the admin API key once. Running it again keeps your configuration and data, which is how you [upgrade](upgrade.html).

| What | Where |
| --- | --- |
| Address | `127.0.0.1:8090` |
| Configuration | `/etc/asura/config.yaml` |
| Database | `/var/lib/asura` |
| Binary | `/usr/local/bin/asura` |

Check that it runs, and read its log:

```sh
curl --fail http://127.0.0.1:8090/api/v1/health
sudo journalctl -u asura -n 50 --no-pager
```

To use it from another computer, [set up HTTPS](deployment.html) first.

## Build and run locally {#build-and-run-locally}

You need Go 1.27.5 and the [Tailwind 4.2.1 standalone CLI](https://github.com/tailwindlabs/tailwindcss/releases/tag/v4.2.1), saved as an executable named `tailwindcss` in the repository root.

```sh
git clone https://github.com/y0f/asura.git
cd asura
make build
./asura --setup
```

Save the API key and put its hash in a `config.yaml`:

```yaml
server:
  listen: "127.0.0.1:8090"
database:
  path: "asura.db"
auth:
  api_keys:
    - name: admin
      hash: "PASTE_HASH_FROM_SETUP"
      super_admin: true
  session:
    cookie_secure: false # plain HTTP on this computer only
```

```sh
./asura --config config.yaml
```

Open <http://localhost:8090> and sign in with the API key.

<span id="development-and-checks"></span>
To work on Asura itself, read [CONTRIBUTING.md](https://github.com/y0f/asura/blob/main/CONTRIBUTING.md).

## Release binaries and probe agents {#release-binaries-and-probe-agents}

[Releases](https://github.com/y0f/asura/releases) have server and agent binaries for Linux on amd64 and arm64. Download them with `checksums.txt`, then check them:

```sh
sha256sum --check --ignore-missing checksums.txt
gh attestation verify ./asura-linux-amd64 --repo y0f/asura
```

Keep `LICENSE` and `THIRD_PARTY_NOTICES.txt` with any copy you pass on.

Give the server binary its short name and make it executable:

```sh
install -m 755 asura-linux-amd64 asura
```

Then run it as in [the source build](#build-and-run-locally), from `./asura --setup` on. An agent runs checks from another location, as [Run an agent](api-guide.html#running-an-agent) shows.

## Create your first monitor {#create-your-first-monitor}

1. Click **New monitor**, enter the URL of a website and save.
2. Open **Notifications**, add a [channel](notifications.html) and test it.

By default Asura checks every 60 seconds and opens an incident after three failures in a row. Every enabled channel is alerted unless you [choose channels](notifications.html#per-monitor-routing) for the monitor.

Next, [put Asura behind HTTPS](deployment.html) to reach it from elsewhere, and [set up backups](backup.html).
