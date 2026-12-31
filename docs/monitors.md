---
title: "Monitors"
description: "Monitor websites, APIs and network services with Asura. Configure HTTP, DNS, TLS, heartbeat and other checks, assertions and remote probes."
permalink: "/monitors.html"
---

# Monitors {#monitors}

A monitor is one thing Asura watches. Click **New monitor**, choose a type and enter what to check. This page lists the types and their settings, under the names the [API](api.html) uses.

To watch something on your own network, first set [`allow_private_targets`](configuration.html#monitor-settings).

## Types {#types}

| Type | Target | Up when |
| --- | --- | --- |
| [`http`](#http) | URL | The response has the expected status |
| [`http_multi`](#http-multi-step) | URL, for display. The form takes it from the first step | Every request in a sequence succeeds |
| [`tcp`](#tcp) | `host:port` | The port accepts a connection |
| [`udp`](#udp) | `host:port` | The datagram was sent, or the expected reply came back |
| `icmp` | Host | The host answers a ping |
| [`dns`](#dns) | Name | The record exists |
| [`tls`](#tls) | `host` or `host:port` | The certificate is valid and not about to expire |
| [`domain`](#domain-whois) | Domain | The registration is not about to expire |
| [`websocket`](#websocket) | `ws://` or `wss://` URL | The connection opens |
| [`grpc`](#grpc) | `host` or `host:port` | The health service reports serving |
| [`mqtt`](#mqtt) | `host` or `host:port` | The broker accepts the connection |
| [`smtp`](#smtp) | `host` or `host:port` | The mail server greets |
| [`ssh`](#ssh) | `host` or `host:port` | The server sends an SSH banner |
| [`redis`](#redis) | `host` or `host:port` | The server answers `PING` |
| [`postgresql`](#postgresql) | `host` or `host:port` | The server accepts clients |
| [`docker`](#docker) | Container | The container runs |
| [`command`](#command) | Any text. The form uses the command | The program exits with 0 |
| [`heartbeat`](#heartbeat-monitoring) | None | Your job reports success in time |
| [`manual`](#manual-monitoring) | None | You say so |

## Status and incidents {#incident-severity}

| Status | Meaning |
| --- | --- |
| Up | The last check passed |
| Degraded (amber) | It works, but something needs attention, such as a certificate about to expire |
| Down (red) | The check failed |
| Pending | Not checked yet |
| Paused | Not being checked |

An incident opens after `failure_threshold` checks in a row that are not up, and resolves itself after `success_threshold` checks that are. The severity starts as `critical` when the monitor is down and `warning` when it is degraded. While the incident is unresolved, you can change the severity on its page to `warning`, `minor`, `major` or `critical`. If a degraded monitor goes down, Asura raises the same incident to `critical` and [alerts channels again](notifications.html#severity), unless `critical` was already announced.

Asura raises a severity only above the highest one announced, so an incident that you lower after its alert stays lowered while the monitor keeps failing. A severity that somebody acknowledged before the first alert counts as announced.

**Acknowledge** stops an incident's reminders and escalation. **Resolve** closes the incident, but if the monitor is still failing, a new one opens.

## Options {#monitor-fields}

| Field | Default | Meaning |
| --- | --- | --- |
| `interval` | `60` | Seconds between checks, 5 to 86,400 |
| `timeout` | `10` | Seconds a check may take, 1 to 300 |
| `failure_threshold` | `3` | Failures in a row that open an incident |
| `success_threshold` | `1` | Successes in a row that resolve it |
| `retry_interval` | `0` | Seconds between checks [after a failure](#retry-interval), 5 up to `interval`. `0` keeps the normal interval |
| `resend_interval` | `0` | Seconds between reminders while nobody has acknowledged an incident. `0` sends none |
| `notification_channel_ids` | all | [Channels to alert](notifications.html#per-monitor-routing) |
| `escalation_policy_id` | none | [Escalation policy](escalation-policies.html) |
| `sla_target` | `0` | [SLA target](sla.html) in percent. `0` sets none |
| `assertions` | none | [Conditions](#assertions) the result must meet |
| `track_changes` | `false` | Keep the response and alert when it changes |
| `anomaly_sensitivity` | off | Call [unusually slow responses](#anomaly-detection) degraded |
| `upside_down` | `false` | Treat up as down, and anything else as up |
| `proxy_id` | none | [Proxy](api-guide.html#proxies) to check through |
| `agent_enabled`, `agent_ids` | off | [Agents](#agents) that check it too |

The defaults of the first four come from the [server's configuration](configuration.html#monitor-settings).

### Retry interval {#retry-interval}

With an interval of 15 minutes and a `failure_threshold` of 3, an incident can open as late as half an hour after the first failed check. Set `retry_interval` to `30` and it opens after one minute: Asura checks again every 30 seconds until the threshold is reached or a check is up, and then goes back to the normal interval. [Agents](#agents) always keep the normal interval.

## Type settings {#protocol-settings}

These go in `settings`. Every setting is optional unless marked otherwise.

### HTTP {#http}

Without an expected status, any 2xx or 3xx response is up. A [`status_code` condition](#condition-types) replaces that rule.

| Setting | Default | Meaning |
| --- | --- | --- |
| `method` | `GET` | Request method |
| `expected_status` | `0` | The one status that is up. `0` accepts any 2xx or 3xx |
| `headers` | none | Request headers, as an object |
| `body` | none | Request body |
| `body_encoding` | none | `json`, `xml` or `form` sets the `Content-Type` |
| `follow_redirects` | `true` | Follow redirects |
| `max_redirects` | `10` | At most this many, up to 100 |
| `skip_tls_verify` | `false` | Accept an invalid certificate |
| `mtls_ca_cert` | none | Certificate of a private authority, in PEM. Also works without a client certificate. The check then trusts only this authority, also after a redirect |
| `cache_buster` | `false` | Add a unique query parameter to get past caches |
| `auth_method` | none | `basic`, `bearer` or `oauth2` |
| `basic_auth_user`, `basic_auth_pass` | | For `basic` |
| `bearer_token` | | For `bearer` |

```json
{
  "method": "POST",
  "headers": {"X-Client": "asura"},
  "body": "{\"query\":\"ping\"}",
  "body_encoding": "json",
  "auth_method": "bearer",
  "bearer_token": "eyJhbGci...",
  "expected_status": 200
}
```

#### OAuth2 {#oauth2-client-credentials}

Asura gets a token with the client credentials grant and reuses it until it expires.

```json
{
  "auth_method": "oauth2",
  "oauth2_token_url": "https://auth.example.com/oauth/token",
  "oauth2_client_id": "asura",
  "oauth2_client_secret": "secret",
  "oauth2_scopes": "read write",
  "oauth2_audience": "https://api.example.com"
}
```

The token URL must use HTTPS and may not redirect. `mtls_ca_cert` does not apply to it: the machine that runs Asura must trust its certificate. Scopes and audience are optional.

#### Client certificate (mTLS) {#mutual-tls-mtls}

```json
{
  "mtls_enabled": true,
  "mtls_client_cert": "-----BEGIN CERTIFICATE-----\n...",
  "mtls_client_key": "-----BEGIN PRIVATE KEY-----\n..."
}
```

### HTTP, several steps {#http-multi-step}

Up to five requests in order, such as signing in and then fetching a page. The check is down when a request fails or has the wrong status. The response time is that of all steps together.

{% raw %}```json
{
  "steps": [
    {
      "name": "Sign in",
      "method": "POST",
      "url": "https://api.example.com/login",
      "headers": {"Content-Type": "application/json"},
      "body": "{\"user\":\"asura\",\"password\":\"secret\"}",
      "expected_status": 200,
      "extract_var": "token",
      "extract_json": "data.access_token"
    },
    {
      "name": "Profile",
      "method": "GET",
      "url": "https://api.example.com/me",
      "headers": {"Authorization": "Bearer {{token}}"}
    }
  ]
}
```{% endraw %}

`extract_var` names a value for later steps to use as `{% raw %}{{name}}{% endraw %}` in a URL, header or body. Take it from the response with `extract_json`, a path such as `data.token` that cannot point into an array, or with the first group of `extract_regex`.

Of the [conditions](#assertions), only `response_time` and `status_code` work here. `status_code` looks at the last step.

### TCP {#tcp}

```json
{"send_data": "PING\r\n", "expect_data": "PONG"}
```

Sends the text and looks for the expected text in the first 4 KiB of the reply. Without settings, it only connects.

### UDP {#udp}

```json
{"send_data": "ping", "expect_data": "pong"}
```

Set `expect_data`. Without it, the check is up as soon as the datagram is sent, even when nothing listens.
{: .note}

### DNS {#dns}

```json
{"record_type": "MX", "server": "9.9.9.9"}
```

`record_type` is `A` (the default), `AAAA`, `CNAME`, `MX`, `TXT`, `NS` or `SOA`. `server` is the resolver to ask, if not the host's own. Give a `CNAME` check the full name. Check the values with a [`dns_record` condition](#condition-types). An MX record reads `10 mail.example.com.` and an SOA record `primary mailbox serial refresh retry expire minimum`.

### TLS certificate {#tls}

```json
{"warn_days_before": 30}
```

Degraded from this many days before expiry, 30 unless you set it, and down once expired or invalid. For a website, a [`cert_expiry` condition](#condition-types) on its HTTP monitor does the same.

### Domain {#domain-whois}

```json
{"warn_days_before": 30}
```

Degraded from this many days before expiry, 30 unless you set it. Registries limit how often you may ask, so use an interval of an hour or more.

| Status | When |
| --- | --- |
| Up | Registered. Also when the registry publishes no expiry date, as for `.de` and `.nl` |
| Degraded | About to expire, the registry refused to answer, or Asura knows no server for this top-level domain |
| Down | Expired, not registered, or the registry cannot be reached |

### WebSocket {#websocket}

```json
{"headers": {"Authorization": "Bearer token"}, "send_message": "ping", "expect_reply": "pong"}
```

### gRPC {#grpc}

```json
{"service_name": "my.service.v1", "use_tls": true, "skip_tls_verify": false}
```

Uses the standard `grpc.health.v1.Health/Check`. Without a `service_name` it asks about the whole server. The default port is 50051, or 443 with TLS.

### MQTT {#mqtt}

```json
{"topic": "sensors/status", "expect_message": "ready", "username": "asura", "password": "secret", "use_tls": true}
```

With a `topic` it also subscribes, and with `expect_message` it waits for a message that contains that text. The default port is 1883, or 8883 with TLS.

### SMTP {#smtp}

```json
{"port": 587, "starttls": true, "expect_banner": "mail.example.com"}
```

Checks the greeting, and encryption with `starttls`. The default port is 25.

### SSH {#ssh}

```json
{"expected_fingerprint": "sha256-of-the-banner"}
```

The fingerprint is the SHA-256 of the server's **banner**, not of its host key, so it does not prove that you reach the right server. The default port is 22.

### Redis {#redis}

```json
{"password": "secret"}
```

The default port is 6379.

### PostgreSQL {#postgresql}

```json
{"username": "postgres", "database": "postgres"}
```

Asura does not sign in: a server that asks for a password or refuses the user is up. The default port is 5432.

### Docker {#docker}

```json
{"container_name": "nginx", "check_health": true}
```

Up while the container runs. With `check_health` it must also be healthy; a container that is still starting is degraded.

Only a [super administrator](access-control.html#privileged-configuration-and-credentials) can create or edit these monitors. `socket_path` chooses a socket other than `/var/run/docker.sock`, which must be listed in [`monitor.docker_sockets`](configuration.html#monitor-settings).

Access to the Docker socket is root access to the host. Prefer a socket proxy that only allows inspecting containers.
{: .warning}

To accept the risk on a Linux service:

```sh
sudo usermod -aG docker asura
sudo systemctl restart asura
```

### Command {#command}

```json
{"command": "/usr/local/bin/check-queue", "args": ["--max", "100"]}
```

Runs a program on the server, without a shell. Exit code 0 is up.

Only a [super administrator](access-control.html#privileged-configuration-and-credentials) can create or edit these monitors, and the program must be listed in [`monitor.command_allowlist`](configuration.html#monitor-settings).

Never list a program that can run other programs or write files.
{: .warning}

## Heartbeats {#heartbeat-monitoring}

A heartbeat monitor waits for your cron job or worker to call it. Set the interval to how often the job runs, and the grace period to how late it may be:

```sh
curl -X POST https://monitor.example.com/api/v1/monitors \
  -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  -d '{"name":"Nightly backup","type":"heartbeat","interval":86400,"settings":{"grace":900}}'
```

The ping URL is shown **once**, when you create the monitor; the API returns its token. Call it when the job succeeds, and add `/fail` when it fails:

```sh
url=https://monitor.example.com/api/v1/heartbeat/YOUR_TOKEN
if /usr/local/bin/backup; then
  curl --fail --silent "$url"
else
  status=$?
  curl --fail --silent "$url/fail"
  exit $status
fi
```

A reported failure opens an incident at once, and so does a ping that is later than interval plus grace. The next successful ping resolves it. Asura does not look for late pings before the first one.

If the URL is lost or leaked, use **Replace ping URL** on the monitor's page. The old URL stops working at once, and the monitor keeps its history.

A ping with `?status=down`, as scripts for Uptime Kuma send, is a failure too.

## Manual monitors {#manual-monitoring}

For things Asura cannot check, such as a supplier. Set the status on the monitor's page or through the API:

```sh
curl -X POST https://monitor.example.com/api/v1/monitors/7/status \
  -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  -d '{"status":"down","message":"Supplier reports an outage"}'
```

`down` and `degraded` open an incident and `up` resolves it.

## Assertions {#assertions}

Conditions can turn a passing check into down or degraded, but never a failing one into up.

### Conditions {#condition-types}

| Type | Looks at | Operators |
| --- | --- | --- |
| `status_code` | HTTP status | `eq` `neq` `gt` `lt` `gte` `lte` |
| `response_time` | Milliseconds | `eq` `neq` `gt` `lt` `gte` `lte` |
| `cert_expiry` | Days until the certificate expires | `eq` `neq` `gt` `lt` `gte` `lte` |
| `body_contains` | Text in the response, or in a command's output | `contains` `not_contains` |
| `body_regex` | Pattern in the response | `matches` `not_matches` |
| `json_path` | A value in a JSON response, such as `data.items[0].id` | `eq` `neq` `contains` `not_contains` `gt` `lt` `gte` `lte` `exists` |
| `header` | A response header | The same as `json_path` |
| `dns_record` | DNS records | `contains` `eq` |

Every monitor type has a response time. The form offers the other types only where the check fills them:

| Monitor type | Also |
| --- | --- |
| `http` | All except `dns_record`. `cert_expiry` needs HTTPS |
| `http_multi`, `grpc` | `status_code` |
| `command` | `status_code`, which is the exit code, and `body_contains`, `body_regex`, `json_path` on the output |
| `domain` | `body_contains`, `body_regex`, `json_path` on the registry's answer |
| `tls` | `cert_expiry` |
| `dns` | `dns_record` |

The API accepts the others too, but they then compare with an empty value and usually fail.

`json_path` and `header` name the value in `target`. Only the first 1 MiB of a response is read, and nothing of one to `TRACE`, which repeats the request with its credentials.

- A header that is sent more than once, such as `Set-Cookie`, matches when one of its values does. `neq` and `not_contains` need all of them to differ.
- A JSON `null` compares as `null`.
- `cert_expiry` counts whole days: 0 on the last day, and negative once the certificate has expired.
- All conditions of a check together get 5 seconds, after which the check fails. Patterns with many large repetitions, such as `(.?){1000}` 40 times, are refused.

### Structure {#structure}

Conditions form groups. `operator` says whether all (`and`) or any (`or`) must hold, within a group and between groups. A condition with `"degraded": true` makes the monitor degraded instead of down.

```json
{
  "operator": "and",
  "groups": [
    {
      "operator": "or",
      "conditions": [
        {"type": "status_code", "operator": "eq", "value": "200"},
        {"type": "status_code", "operator": "eq", "value": "204"}
      ]
    },
    {
      "operator": "and",
      "conditions": [
        {"type": "response_time", "operator": "lt", "value": "5000"},
        {"type": "response_time", "operator": "lt", "value": "2000", "degraded": true}
      ]
    }
  ]
}
```

The status must be 200 or 204. From 2 seconds the monitor is degraded, and from 5 seconds it is down.

## Maintenance {#maintenance}

Checks continue during maintenance. Asura waits until the window ends to announce a new incident or a [severity increase](notifications.html#severity) that still applies. Acknowledging a new incident suppresses its opening alert. If an incident was already announced, Asura still sends its resolution during maintenance.

These checks do not count towards uptime and [SLA](sla.html#error-budget), whether they are up or down. That is decided when a check is saved, so adding, changing or deleting a window later does not change the uptime of the past. Checks from before the upgrade to 4.1.3 still count, so an SLA report over that time contains both. A result that an [agent](#agents) sends late is judged by when its check started, or by when it arrives if the agent's clock is ahead or the result has no `checked_at`. For manual maintenance, what counts is whether that is on when the result arrives. The checks stay in the list of checks. The 24-hour graph on the dashboard and the 30-day chart leave them out, but the charts up to 7 days still include them, and so do response-time percentiles for the checks that were up.

| Mode | Active |
| --- | --- |
| One time | From start to end |
| Daily, weekly, monthly | From the first one on, at the same time and for as long. A month without the day of the first one uses its last day |
| Cron expression | From each time the expression matches, for as long as you enter. In the API, that is the time from `start_time` to `end_time` |
| Manual | While you have it switched on |

Maintenance that repeats keeps its time of day in its **time zone**, also when daylight saving time begins or ends. Without a time zone, a cron expression follows the server's clock and the others follow UTC.

On the day the clocks change:

| Mode | An hour is skipped | An hour is repeated |
| --- | --- | --- |
| Daily, weekly, monthly | A start in that hour moves an hour later. The window is never shorter than usual | A start in that hour is the first of the two. A window that includes the hour lasts an hour longer |
| Cron expression | A time in that hour does not match | A time in that hour matches twice |

Visitors of your status pages see a window only if you [show it there](status-pages.html#maintenance).

## Slow responses {#anomaly-detection}

With an anomaly sensitivity, a check that passes but is far slower than usual is degraded. Usual is the average of the last seven days, once there are 30 successful checks.

| Sensitivity | Degraded when slower than average by |
| --- | --- |
| Low | 3 standard deviations |
| Medium | 2 |
| High | 1.5 |

## Checking from several places {#agents}

An [agent](api-guide.html#agents) runs checks from another location. Create one under **Agents**, then select it on the monitor. The server keeps checking too, and the monitor shows the worst status of all locations. A location that has been silent for three intervals, and for at least two minutes, plus the timeout, is left out. To hear about a silent agent, alert on the metric [`asura_agent_up`](api-guide.html#metrics-read-auth).

Select only agents you trust. They receive the monitor's target, headers and request bodies.
{: .warning}

Of the [conditions](#assertions), only `status_code`, `response_time` and `dns_record` apply to an agent's results.

Monitors that use a proxy, a saved password, token or certificate, Docker or a command are only checked by the server.

<span id="additional-monitor-types"></span><span id="uptime-heatmap"></span><span id="inspecting-private-diagnostics"></span>

## If something looks wrong {#troubleshooting}

| You see | Reason |
| --- | --- |
| No error message or response body | Your key needs [`diagnostics.read`](access-control.html#diagnostic-access) |
| A check of a private address fails | [`allow_private_targets`](configuration.html#monitor-settings) is off |
| Ping fails but the host is up | If the message says `permission denied`, the system does not let Asura send pings. The installer allows them where no group may send any. After an installation by hand, or a warning from the installer, [allow them yourself](getting-started.html#allow-pings) |
| No uptime for a heartbeat or manual monitor | Uptime and response times come from checks, which these do not have |
