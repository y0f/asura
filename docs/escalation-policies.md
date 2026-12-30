---
title: "Escalation policies"
description: "Escalate unresolved Asura incidents with timed notification steps. Configure policy delays, repeats and monitor assignments."
permalink: "/escalation-policies.html"
---

# Escalation policies {#escalation-policies}

An escalation policy alerts more people the longer an incident goes unanswered. It stops when someone acknowledges the incident, or when the incident is resolved.

## Create a policy {#creating-a-policy}

1. Under **Escalation policies**, click **New policy**.
2. Add steps. For each step, choose a delay in minutes, a minimum severity and the channels to alert.
3. Select the policy on each [monitor](monitors.html#monitor-fields) that should use it.

<span id="assigning-to-a-monitor"></span>

For example:

| Step | Delay | Alerts | Sent |
| --- | --- | --- | --- |
| 1 | 5 | Team chat | 5 minutes after the incident opens |
| 2 | 10 | On-call phone | 10 minutes later |
| 3 | 30 | Manager | 30 minutes after that |

With **Repeat**, the policy starts over after the last step. It waits for the delay of step 1, and for at least five minutes.

## Minimum severity {#minimum-severity}

Each step checks the incident's current severity when the step is due. The levels are `warning` (the default, all incidents), `minor`, `major` and `critical`. If the severity is below the threshold, the policy skips the alert and starts the next delay as usual. If delivery is delayed, Asura checks the severity again before sending.

For example, set the first step to alert a pager after five minutes at `critical`. Set the second to alert team chat after another ten minutes at `warning`. A warning that lasts fifteen minutes reaches team chat without paging anyone.

If the incident gets worse later, the policy continues from its current step. A skipped step runs again only if the policy repeats. The monitor's [normal severity alerts](notifications.html#severity) still apply.

## How it works {#how-it-works}

- The monitor's normal alerts are sent as well.
- Steps send to the enabled channels they name. They ignore the monitor's routing and each channel's event and [severity filters](notifications.html#minimum-severity).
- Steps can be up to 30 seconds late. During maintenance they wait until it ends.
- Incidents that were already open when you assign a policy do not use it.
- A step that meets its threshold alerts the enabled channels it names. An [on-call rotation](api-guide.html#on-call-rotations) does not change that.

## API {#api}

```sh
curl -X POST https://monitor.example.com/api/v1/escalation-policies \
  -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  -d '{
    "name": "Production",
    "enabled": true,
    "repeat": false,
    "steps": [
      {"delay_minutes": 5, "min_severity": "critical", "notification_channel_ids": [1]},
      {"delay_minutes": 10, "min_severity": "warning", "notification_channel_ids": [2]}
    ]
  }'
```

<span id="permissions"></span><span id="list-policies"></span><span id="get-policy"></span><span id="create-policy"></span><span id="update-policy"></span><span id="delete-policy"></span>

Creating a policy or changing its steps needs `notifications.read` too. The [API reference](api.html) has the rest.
