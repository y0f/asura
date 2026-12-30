---
title: "API guide"
description: "How the Asura API treats saved credentials, private diagnostics, proxies, status badges, live events, metrics, remote agents and configuration transfer."
permalink: "/api-guide.html"
---

# API guide {#api-guide}

The [API reference](api.html) lists every endpoint. This guide covers what they have in common, and how to connect agents, Prometheus and other tools.

## First request {#permissions}

```sh
curl -H "X-API-Key: $KEY" https://monitor.example.com/api/v1/monitors
```

The [key](configuration.html#generating-a-key) goes in `X-API-Key`. Add your base path, if you have one, before `/api`. A key sees and changes only what its [permissions](access-control.html) allow.

Errors look like this. Act on `code`, as the text can change:

```json
{"error": "monitor not found", "code": "not_found"}
```

## Updating a monitor {#updating-a-monitor}

<span id="monitors"></span>

A `PUT` replaces the monitor, so read it, change what you want and send it all back:

```sh
url=https://monitor.example.com/api/v1/monitors/1
curl --fail -H "X-API-Key: $KEY" "$url" | jq '.sla_target = 99.9' > monitor.json
curl --fail -X PUT -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  --data-binary @monitor.json "$url"
```

For a heartbeat monitor, take the inner object with `jq '.monitor | ...'`.

Groups, channels, tags, proxies, agents and escalation policies that you leave out stay as they are. An empty list or `null` removes them.

## Stored credentials {#stored-credentials}

Asura never returns a saved password, token, header value or request body. It returns them blank, and shows only the scheme and host of a URL, whose path can hold a secret.

| To | Send |
| --- | --- |
| Keep a saved value | It blank, as you received it |
| Replace it | The new value |
| Remove it | Its name in `clear_secrets`, such as `["bearer_token", "headers.X-Token"]` |

To shorten a URL to its scheme and host, also name it in `clear_secrets`, such as `target`. Otherwise Asura takes it for the one it showed you.

The addresses of ntfy, Gotify and Matrix channels are shown without a user name and password. Sending such an address back keeps them. To remove them, name the setting in `clear_secrets`, such as `server_url`.

Changing **where a credential goes**, such as the target, `Host` header, proxy, agents, mail server or recipients, requires entering it again or removing it. Otherwise someone who may edit a monitor could have its password sent to themselves. The address of a proxy cannot change while monitors with saved credentials or a hidden URL path use it. For the same reason, the token of an agent cannot be replaced while it receives saved credentials or a hidden URL path. Super administrators are exempt.

The steps of a [multi-step check](monitors.html#http-multi-step) with saved values cannot be added to or reordered for the same reason.

## Diagnostic fields {#diagnostic-fields}

Without [`diagnostics.read`](access-control.html#diagnostic-access) on a monitor, these come back empty or as a fixed summary:

| Object | Hidden |
| --- | --- |
| Check result | `message`, `headers`, `body`, `body_hash`, `cert_fingerprint`, `dns_records` |
| Content change | Hashes and the difference |
| Incident | `cause`, and the messages of its timeline |
| Monitor | `assertions`, and the extraction rules of a multi-step check |

Sending hidden assertions back empty keeps them. To remove them, send `"clear_secrets": ["assertions"]`.

<span id="sla-reports"></span><span id="maintenance-windows"></span><span id="status-pages"></span>

## Proxies {#proxies}

| Proxy | Works with |
| --- | --- |
| HTTP | `http`, `websocket` |
| SOCKS5 | `http`, `websocket`, `tcp`, `tls`, `domain`, `grpc`, `mqtt`, and `dns` with a `server` |

When a proxy is off or unreachable the check fails; Asura never connects without it. Agents do not use proxies, so a monitor with one is checked by the server only.

A proxy can reach private addresses even when `allow_private_targets` is off. Asura refuses names that it resolves to a private address, but the proxy looks them up itself. Restrict the proxy to prevent that.
{: .warning}

## Badges {#status-badges}

For any monitor on a public status page without a password:

```markdown
![Status](https://monitor.example.com/api/v1/badge/1/status)
![Uptime](https://monitor.example.com/api/v1/badge/1/uptime?label=API)
```

`status`, `uptime`, `response` and `cert` are available. `label` changes the text on the left.

## Prometheus {#metrics-read-auth}

<span id="server-sent-events"></span>

Create a key with `permissions: [metrics.read]` and save it in a file. In Prometheus 2.55 or later:

```yaml
scrape_configs:
  - job_name: asura
    scheme: https
    metrics_path: /metrics
    http_headers:
      X-API-Key:
        files: [/etc/prometheus/asura.key]
    static_configs:
      - targets: [monitor.example.com]
```

The metrics include the names and tags of all monitors, whatever the key's scopes. A tag becomes a label that starts with `tag_`, in which any character but a letter or digit is written as `_` and its hexadecimal value: `team name` becomes `tag_team_20name`.

`asura_agent_up` is 1 for an [agent](#agents) that reported in the last two minutes, and 0 for one that is offline or never connected. It is only there when the key also has `agents.read`. Give an alert on it a `for` of a few minutes: after the server itself was down for two minutes or more, agents are 0 until they report again.

## Agents {#agents}

An agent checks monitors from another location. It connects to your server, so it needs no open port. [Monitors](monitors.html#agents) explains how its results count.

### Run an agent {#running-an-agent}

1. Under **Agents**, create an agent and copy the run command for your machine, amd64 or arm64. It is shown once.
2. Download the agent for that machine from the [release](https://github.com/y0f/asura/releases) that your server runs.
3. Start it, here on amd64:

   ```sh
   chmod +x asura-agent-linux-amd64
   ASURA_AGENT_TOKEN=YOUR_AGENT_TOKEN ./asura-agent-linux-amd64 --server https://monitor.example.com
   ```

4. Select the agent on the monitors it should check.

It stops when you close the terminal. To keep it running, [install it as a service](#agent-service).

| Flag | Default | Meaning |
| --- | --- | --- |
| `--server` | required | Your server, with its base path if it has one. HTTPS, without redirects |
| `--token-file` | none | File to read the token from, instead of `ASURA_AGENT_TOKEN` |
| `--interval` | `30s` | How often to ask for work |
| `--concurrency` | `10` | Checks to run at once |
| `--allow-private` | `false` | Check private addresses too |
| `--insecure-http` | `false` | Allow a server without HTTPS, which exposes the token |

The token cannot be an argument, because other users of the machine could read it. If it is lost or leaked, use **Replace token** under **Agents**, then start the agent with the new one. The old token stops working at once, and the agent keeps its monitors.

Deleting an agent removes it from its monitors.

### Run the agent as a service {#agent-service}

This needs systemd 247 or later.

1. Download `asura-agent.service` from the same release. In its `ExecStart` line, enter the address of your server and add any other flags.
2. Install both files. On arm64, use `asura-agent-linux-arm64`:

   ```sh
   sudo install -m 755 asura-agent-linux-amd64 /usr/local/bin/asura-agent
   sudo install -m 644 asura-agent.service /etc/systemd/system/
   ```

3. Save the token in a file that only root can read. Paste it after the second command, then press Enter and Ctrl+D:

   ```sh
   sudo install -m 600 /dev/null /etc/asura-agent.token
   sudo tee /etc/asura-agent.token > /dev/null
   ```

4. Start the service and read its log:

   ```sh
   sudo systemctl enable --now asura-agent
   sudo journalctl -u asura-agent -n 50 --no-pager
   ```

To upgrade, install the new binary as in step 2 and run `sudo systemctl restart asura-agent`. After you replace the token, save the new one as in step 3 and restart the service in the same way.

### Write your own agent {#agent-endpoints-x-agent-token-auth}

Fetch jobs and post results with the token in `X-Agent-Token`; the [reference](api.html) has both endpoints. Copy a job's `config_revision` into its result, and set `checked_at` when you send it later. A result for a monitor that was edited in the meantime is rejected, and one older than a result you already sent only goes into the history.

## On-call rotations {#on-call-rotations}

A rotation tells your own tools who is on call, at `/api/v1/on-call/current`. Turns last 24 hours or seven days.

A rotation does not route alerts.
{: .note}

## Export and import {#export-import}

```sh
curl --fail -H "X-API-Key: $KEY" https://monitor.example.com/api/v1/export > asura.json

curl --fail -X POST -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  --data-binary @asura.json 'https://monitor.example.com/api/v1/import?mode=merge'
```

Both need a super administrator. [Backup and restore](backup.html#json-configuration-export) explains what the file holds and what `mode=replace` deletes. To assign monitors to agents with other names, add pairs of agent IDs, in the file and on the server: `agent_mapping=7:2,8:5`.
