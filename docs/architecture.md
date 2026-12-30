---
title: "Architecture"
description: "Explore Asura's Go server, scheduler, probe agents, SQLite storage and embedded web interface. Understand its runtime and data flow."
permalink: "/architecture.html"
---

# Architecture {#architecture}

For contributors, and anyone who wants to know how Asura behaves under load or after a crash.

## From check to alert {#pipeline}

```
scheduler -> workers -> result processor -> database -> outbox -> channels
               agents ------^
```

Everything runs in one process. Pages are rendered in Go with [templ](https://templ.guide), and use HTMX and Alpine.js in the browser. All assets are embedded in the binary.

### Scheduler {#scheduler}

A heap ordered by due time. Due monitors go to the workers, longest overdue first. When all workers are busy, monitors stay due, so a check can be late but is never dropped. A late check stands in for the runs it missed, which `asura_scheduler_jobs_dropped_total` counts. If that keeps rising, raise [`monitor.workers`](configuration.html#monitor-settings).

A monitor has at most one check in progress on the server. After a start, the first checks are spread over at most 30 seconds.

### Workers {#worker-pool}

A fixed number of goroutines, 50 by default. Each runs one check within the monitor's timeout and evaluates its assertions, so slow conditions hold up only their own monitor.

<span id="checker-registry"></span>

`internal/checker` has one checker for each of the 17 types that Asura checks itself. Their dialers refuse private addresses unless the configuration allows them.

### Result processor {#result-processor}

It records the check and the monitor's new status in one transaction. The transaction first confirms that the monitor has not been edited since the check began; if it has, the result is discarded. Each [location](monitors.html#agents) has a status of its own, and the worst one counts.

Then it opens, updates or resolves the incident, and tells open pages through server-sent events.

### Outbox {#dispatcher}

An alert is saved in the same transaction as the change it reports, with a row for each recipient. A delivery worker leases a row and keeps it until the alert is sent, so a crash cannot lose an alert, but can [repeat it](notifications.html#delivery-and-shutdown). Rows hold channel IDs, never credentials.

## Storage {#storage}

SQLite runs in WAL mode, with one connection that writes and a pool that reads.

Checks are summed up by hour and by day, and the source of every check is kept with it: only real checks count towards uptime, not statuses set by hand. Checks during maintenance are marked when they are saved, and left out of the sums.

The [PostgreSQL build](deployment.html#optional-postgresql-build) has the same shape: one writer, and a lock that keeps a second server out. Most queries are shared, but each database has its own hand-written schema. Standard binaries do not contain the PostgreSQL driver, and agents contain no database at all.

## Source {#project-structure}

| Path | Holds |
| --- | --- |
| `cmd/asura`, `cmd/asura-agent` | The server and the agent |
| `cmd/apidocs`, `cmd/docscheck`, `cmd/notices`, `cmd/readmeart` | Tools for the documentation, licences and README pictures |
| `internal/monitor`, `checker`, `assertion`, `incident` | Checking |
| `internal/notifier`, `escalation`, `sla` | Alerting and reports |
| `internal/storage` | SQL, schemas and migrations |
| `internal/app` | Operations shared by the API and the web interface |
| `internal/api`, `web`, `server` | HTTP |
| `internal/config`, `httputil` | Configuration and permissions |
| `internal/redact`, `logsafe`, `safenet`, `pageauth`, `totp` | Keeping secrets and networks safe |
| `internal/web/views`, `web` | Templates, styles and assets |
| `internal/apidocs` | The API specification and its pages |
| `docs` | This site |
