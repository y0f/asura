---
title: "Configuration"
description: "Configure Asura's server, SQLite or optional PostgreSQL storage, API keys, sessions and monitoring settings. Includes environment variables and deployment options."
permalink: "/configuration.html"
---

# Configuration {#configuration}

Asura reads `config.yaml` when it starts, so restart it after a change. It ignores a key it does not know, such as a misspelled one, and logs a warning with its name and line. Monitors, channels and status pages are not in this file: you manage them in the web interface or through the API. The smallest working file is in [getting started](getting-started.html#build-and-run-locally), and a commented one is [config.example.yaml](https://github.com/y0f/asura/blob/main/config.example.yaml).

## Environment variables {#environment-variables}

| In the file | Becomes |
| --- | --- |
| `${NAME}` | The variable's value, or nothing when it is not set |
| `$NAME` | The variable's value, or `$NAME` unchanged when it is not set |
| `$$` | A dollar sign |

A password that contains `$$` must therefore be written with `$$$$`.

## Server {#server-settings}

Under `server`:

| Setting | Default | Meaning |
| --- | --- | --- |
| `listen` | `127.0.0.1:8090` | Address to listen on |
| `external_url` | `http://{listen}{base_path}`, with `localhost` for `0.0.0.0` and `https` if `tls_cert` is set | Public URL, used in links, such as those in [alerts](notifications.html#links), and to recognise forms that Asura sent |
| `base_path` | empty | Path prefix, such as `/asura` |
| `trusted_proxies` | none | Addresses or CIDR ranges of your reverse proxies |
| `rate_limit_per_sec` | `30` | Requests per second for each client |
| `rate_limit_burst` | `60` | Requests a client may make at once |
| `max_body_size` | `1048576` | Largest request, in bytes. An import may have 32 MiB, agent results 10 MiB |
| `web_ui_enabled` | `true` | `false` serves [only the API](deployment.html#api-only), without status pages |
| `cors_origins` | none | Origins whose pages may call the API from a browser |
| `frame_ancestors` | none | Sites that may show Asura in a frame. `self` is Asura itself |
| `tls_cert`, `tls_key` | none | Certificate and key files, to serve HTTPS without a proxy |
| `read_timeout`, `write_timeout` | `30s` | Time limits for a request |
| `idle_timeout` | `120s` | How long an idle connection stays open |

The client address, which rate limits and logs use, is the last entry of `X-Forwarded-For` that is not a trusted proxy. `X-Real-IP` counts only without that header, and `CF-Connecting-IP` never does: behind Cloudflare, trust its address ranges. IPv6 clients are limited by their /64 network.

## Database {#database-backend}

Under `database`:

| Setting | Default | Meaning |
| --- | --- | --- |
| `driver` | `sqlite` | `sqlite`, or `postgres` in a [PostgreSQL build](deployment.html#optional-postgresql-build) |
| `path` | `asura.db` | SQLite file |
| `dsn` | none | PostgreSQL connection string |
| `max_read_conns` | `4` | Connections for reading. Public status pages use at most half of them, and always at least one |
| `encryption_key` | none | [Encrypts stored credentials](#encryption-at-rest) |
| `retention_days` | `90` | How long to keep check results, resolved incidents, changes, the audit log and notification history |
| `request_log_retention_days` | `7` | How long to keep the request log |
| `retention_period` | `1h` | How often to clean up |

The numbers and durations must be positive.

```yaml
database:
  driver: postgres
  dsn: "${ASURA_DATABASE_DSN}"
  encryption_key: "${ASURA_ENCRYPTION_KEY}"
```

For a PostgreSQL server on another machine, verify its certificate with `sslmode=verify-full`.

### Encryption {#encryption-at-rest}

With an `encryption_key`, Asura encrypts monitor settings, channel settings, proxy passwords and two-factor secrets with AES-256-GCM. The rest of the database is not encrypted. Generate a key with `asura --setup`; Asura warns when it is missing or shorter than 32 characters.

Back up the key apart from the database, and never replace one in use. Without it, the encrypted values are lost and Asura does not start.
{: .warning}

A value saved before you set the key is encrypted the next time it is saved.

### History {#data-rollup}

Asura sums up check results by hour and by day before deleting them, so charts and uptime reach back further than `retention_days`. Hourly sums are kept for 90 days and daily sums for a year.

## Sign-in {#authentication}

Everyone signs in with an API key. There are no passwords or user accounts. A key is an entry under `auth.api_keys`, with what it [may do](access-control.html):

```yaml
auth:
  api_keys:
    - name: admin
      hash: "${ASURA_ADMIN_KEY_HASH}"
      super_admin: true
```

| Setting | Default | Meaning |
| --- | --- | --- |
| `auth.session.lifetime` | `24h` | How long a browser stays signed in without using Asura, at least `1m` |
| `auth.session.cookie_secure` | `true` | Send the session cookie over HTTPS only |
| `auth.login.rate_limit_per_sec` | `0.2` | Sign-in attempts per second for each client |
| `auth.login.rate_limit_burst` | `5` | Attempts a client may make at once |
| `auth.totp.required` | `false` | Refuse web sign-in with keys that have no two-factor code |

### Generate a key {#generating-a-key}

```sh
asura --setup
```

This prints a new API key, its hash and an encryption key. Put the hash in `config.yaml` and give the API key, which cannot be recovered, to its user.

Use the encryption key only if Asura has none yet. If it has one, keep that and ignore the new one: with another key, Asura cannot read its [stored credentials](#encryption-at-rest) and does not start.
{: .warning}

In Docker, use `docker compose run --rm --no-deps asura --setup`.

To use a key of your own, at least 32 random characters:

```sh
asura --hash-key -
```

Asura then asks for the key. Do not put the key itself in the command, where other users of the machine can read it.

### Use a key {#using-a-key}

Enter it on the sign-in page, or send it with an API request:

```sh
curl -H "X-API-Key: $KEY" https://monitor.example.com/api/v1/monitors
```

Removing or replacing a key ends its sessions.

### Two-factor sign-in {#two-factor-sign-in}

Add `totp: true` to a key in `config.yaml`, create its secret and restart Asura:

```sh
sudo -u asura asura --config /etc/asura/config.yaml --setup-totp admin
```

In Docker:

```sh
docker compose run --rm --no-deps asura --setup-totp admin
```

Enter the secret it prints in an authenticator app. To test a code from the app, use `--verify-totp admin 123456` instead; `--remove-totp admin` starts over.

API requests need only the key.

### Roles and permissions {#roles}

<span id="custom-permissions"></span><span id="resource-scopes"></span><span id="config"></span>

See [access control](access-control.html).

## Monitoring {#monitor-settings}

Under `monitor`:

| Setting | Default | Meaning |
| --- | --- | --- |
| `workers` | `50` | Checks that can run at once |
| `default_interval` | `60s` | Time between checks of a new monitor |
| `default_timeout` | `10s` | Time limit of a new monitor's checks |
| `failure_threshold` | `3` | Failures in a row that open a new monitor's incident |
| `success_threshold` | `1` | Successes in a row that resolve it |
| `adaptive_intervals` | `true` | [Adapt the time between checks](#adaptive-intervals) |
| `heartbeat_check_interval` | `30s` | How often to look for missed heartbeats |
| `allow_private_targets` | `false` | Let checks and alerts reach private addresses |
| `private_smtp_hosts` | none | Mail servers that alerts may use on a private address |
| `command_allowlist` | none | Programs [command checks](monitors.html#command) may run |
| `docker_sockets` | `/var/run/docker.sock` | Sockets [container checks](monitors.html#docker) may use |

To monitor your own network, set `allow_private_targets: true`. It is off so that someone who can add monitors cannot use Asura to probe the network it runs in.
{: .note}

If the log says that checks are running late, raise `workers`.

### Adaptive intervals {#adaptive-intervals}

Asura checks a stable monitor less often: after 60 successes in a row, the interval grows in steps to twice its value. When such a monitor fails, the next check comes after half the interval, and then at the normal one. A [retry interval](monitors.html#retry-interval) can bring these checks forward. Set `adaptive_intervals: false` to keep the interval you chose. Retry intervals still apply then.

## Subscriptions {#subscriptions}

Visitors can [subscribe to a status page](status-pages.html#subscriptions) when this is on. Email needs a mail server, with at least `host` and `from`. Without one, visitors can only use a webhook.

```yaml
subscriptions:
  enabled: true
  smtp:
    host: "smtp.example.com"
    port: 587
    username: "status@example.com"
    password: "${SMTP_PASSWORD}"
    from: "status@example.com"
    tls_mode: "starttls_required"
```

The values of `tls_mode` are the same as for [email alerts](notifications.html#email-smtp).

## Logging {#logging}

| Setting | Default | Values |
| --- | --- | --- |
| `logging.level` | `info` | `debug`, `info`, `warn` or `error` |
| `logging.format` | `text` | `text` or `json` |

<span id="keyboard-shortcuts"></span><span id="maintenance-scheduling"></span>
For maintenance windows, see [monitors](monitors.html#maintenance).
