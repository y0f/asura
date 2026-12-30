---
title: "SLA reports"
description: "Review monthly uptime and error budgets in Asura. Learn how SLA targets, check samples, reports and budget alerts are calculated."
permalink: "/sla.html"
---

# SLA reports {#sla-targets-reporting}

Give a monitor a target, such as 99.9% uptime, and Asura reports each month whether it was met and how much downtime is left.

## Set a target {#setting-an-sla-target}

Edit the monitor, open **Advanced** and enter its **SLA target**. `0` removes it. Heartbeat and manual monitors cannot have one.

In the API, set `sla_target` and send the [complete monitor](api-guide.html#updating-a-monitor).

## Error budget {#error-budget}

The error budget is the downtime the target allows in a calendar month, in UTC. For 30 days:

| Target | Budget |
| --- | --- |
| 99% | 7h 12m |
| 99.5% | 3h 36m |
| 99.9% | 43m 12s |
| 99.95% | 21m 36s |
| 99.99% | 4m 19s |

Uptime is the share of checks that were up; degraded counts as not up. The budget spent is the rest of the checks, times the length of the month so far. It is an estimate: Asura assumes the same uptime for times without checks. Checks added by a [retry interval](monitors.html#retry-interval) count too, so a short failure weighs more.

Checks during [maintenance](monitors.html#maintenance) do not count. For that time too, Asura assumes the uptime of the other checks.

## Read the report {#sla-report}

<span id="monitor-detail"></span><span id="api-endpoints"></span>

**SLA report** shows every monitor that has a target, for the month you choose. The monitor's own page shows the current month.

| Status | Meaning |
| --- | --- |
| Within budget | More than 10% of the budget is left |
| Budget low | At most 10% is left |
| Budget spent | The month is over its budget |
| No checks | Nothing was measured outside maintenance |

The [API](api.html) returns the same report. Without checks its values are `null`, not 100%.

## Get alerts {#breach-alerts}

Asura sends `sla.breach` when a budget is low or spent, once a month for each. A [channel](notifications.html#events) that receives only some events must include this one. Nothing is sent during maintenance.
