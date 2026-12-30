---
title: "Deployment"
description: "Deploy Asura with Docker or systemd. Configure HTTPS, reverse proxies, trusted headers, subpaths and persistent storage."
permalink: "/deployment.html"
---

# Deployment {#deployment}

To reach an [installed Asura](getting-started.html) from elsewhere, keep it on its private address and put an HTTPS reverse proxy in front.

## Configure the public address {#configure-the-public-address}

Add this to `config.yaml`, then [restart Asura](#restart):

```yaml
server:
  external_url: "https://monitor.example.com"
  trusted_proxies: ["127.0.0.1", "::1"]
auth:
  session:
    cookie_secure: true
```

To serve Asura under a path, set both:

```yaml
server:
  base_path: "/asura"
  external_url: "https://example.com/asura"
```

`trusted_proxies` holds the addresses your proxy connects from. Asura believes the client address and HTTPS headers from these addresses, so list only your own proxies.
{: .warning}

### In Docker {#docker}

Keep the `listen` address and database path of the example. A proxy on the host connects from the gateway address of the Docker network, not from `127.0.0.1`, so list the gateway. With a `base_path`, add it to the health check URL in `docker-compose.yml` too.

### Restart {#restart}

```sh
sudo systemctl restart asura    # Linux service
docker compose restart asura    # Docker
```

## Caddy {#caddy}

Caddy obtains the certificate itself.

```
monitor.example.com {
    @signed_out not header Cookie *asura_session=*
    encode @signed_out zstd gzip
    reverse_proxy 127.0.0.1:8090
}
```

Under a path:

```
example.com {
    redir /asura /asura/ permanent
    @signed_out {
        path /asura/*
        not header Cookie *asura_session=*
    }
    encode @signed_out zstd gzip
    reverse_proxy /asura/* 127.0.0.1:8090
}
```

`encode` compresses pages, scripts and JSON. It skips signed-in browsers, because the size of a compressed page that repeats text from the request can reveal other text on that page (BREACH).

## Nginx {#nginx}

Start from [deploy/nginx.conf](https://github.com/y0f/asura/blob/main/deploy/nginx.conf). It serves Asura under `/asura`; a version for a hostname of its own is at the bottom.

```sh
sudo cp deploy/nginx.conf /etc/nginx/sites-available/asura
sudoedit /etc/nginx/sites-available/asura    # domain, certificates, path
sudo ln -s /etc/nginx/sites-available/asura /etc/nginx/sites-enabled/asura
sudo nginx -t && sudo systemctl reload nginx
```

The example leaves compression off for signed-in browsers, for [the same reason](#caddy). Keep the proxy headers and do not add a path to `proxy_pass`: Asura expects the full path. Live updates need response buffering off, which Asura asks for with `X-Accel-Buffering: no`. Do not configure nginx to ignore that header.

## Use your own interface {#api-only}

To build your own interface on the [API](api.html), turn Asura's off:

```yaml
server:
  web_ui_enabled: false
```

Asura then serves the API and its reference, and answers every error in JSON. It has no pages of its own, so it serves no status pages either: build those from the [status page operations](api.html#status-pages).

Let your proxy send Asura only what belongs to it. The rest of the address, with its 404 and other error pages, is then yours:

```
example.com {
    @asura path_regexp ^/(api/.*|metrics|[a-z0-9-]+/(confirm|unsubscribe))$
    encode @asura zstd gzip
    reverse_proxy @asura 127.0.0.1:8090
    reverse_proxy 127.0.0.1:3000
}
```

The last part of the pattern is for the links in subscription emails.

## Verify the deployment {#verify-the-deployment}

```sh
curl --fail https://monitor.example.com/api/v1/health
```

Include your base path if you have one. Then sign in and make a change.

| Problem | Likely cause |
| --- | --- |
| Asura does not start | `journalctl -u asura` or `docker compose logs asura` says why |
| You are sent back to the sign-in page | The page is not served over HTTPS while `cookie_secure` is on |
| Saving gives "Forbidden" | The proxy does not pass on the `Host` header |
| Links are broken | `base_path` and the proxy's path differ |
| Everyone shares one rate limit | `trusted_proxies` does not list the proxy |

## Data and upgrades {#data-and-upgrades}

To install a new version, follow [Upgrade](upgrade.html).

Keep the SQLite file on a local disk, not on a network share. The systemd service can only write below `/var/lib/asura`; to move the database, change the unit too.

## PostgreSQL {#optional-postgresql-build}

SQLite is the default and needs no setup. Use PostgreSQL if you already run one. It needs a [source build](getting-started.html#build-and-run-locally); release binaries, the installer and the Docker image have SQLite only.

```sh
make build-postgres
./asura-postgres --config config.yaml
```

1. Create an empty database owned by Asura's login role, which needs no other privileges. Asura is tested with PostgreSQL 18.6.
2. Set the [driver and connection string](configuration.html#database-backend).
3. Connect directly, not through a transaction-pooling proxy.

Run one Asura for each database: a second one refuses to start. Asura opens up to `max_read_conns + 2` connections, and stops if it loses the one it writes with, so let your service manager restart it.

Changing the driver does not move your data. An [export and import](backup.html#json-configuration-export) moves the configuration, but not history, sessions or subscribers.
