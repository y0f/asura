---
title: "Access control"
description: "Manage Asura API keys, reusable roles and fine-grained permissions. Scope access to monitors and groups, preserve credentials and use role shorthands."
permalink: "/access-control.html"
---

# Access control {#access-control}

Each API key in `config.yaml` has its own permissions, which apply to the web interface and the API alike. Give every person and program [their own key](configuration.html#generating-a-key), with a role that covers what they need.

## Give a key a role {#define-a-role-and-bind-its-scope}

A role is a list of permissions. A binding gives a key a role on some monitors.

```yaml
auth:
  roles:
    - name: production-editor
      permissions:
        - monitors.read
        - monitors.update
        - incidents.read
        - incidents.acknowledge

  api_keys:
    - name: owner
      hash: "${ASURA_OWNER_HASH}"
      super_admin: true

    - name: production-team
      hash: "${ASURA_PRODUCTION_HASH}"
      role_bindings:
        - role: production-editor
          scope: {group_ids: [2]}
        - role: viewer
          scope: {monitor_ids: [7]}

    - name: wallboard
      hash: "${ASURA_WALLBOARD_HASH}"
      role_bindings:
        - role: viewer
          scope: {all: true}
```

The production team can edit the monitors in group 2 and look at monitor 7. The wallboard can look at everything.

Restart Asura after a change to `config.yaml`. A role name starts with a lowercase letter and has at most 64 lowercase letters, digits, `_` or `-`.

## Built-in roles {#built-in-roles}

| Role | Can |
| --- | --- |
| `viewer` | See monitors, incidents, SLA reports, the request log, notification history and maintenance windows |
| `operator` | Do what a viewer can, pause and resume monitors, set manual statuses, acknowledge and resolve incidents, change their severity, and manage maintenance windows |
| `administrator` | Do everything that has a permission, on everything. Needs `scope: {all: true}` |

<span id="direct-grants-and-role-shorthands"></span>

Three settings on a key work without a binding:

| On a key | Gives it |
| --- | --- |
| `super_admin: true` or `role: admin` | Everything |
| `role: readonly` | Every read permission except `subscribers.read` and `diagnostics.read`, on everything |
| `permissions: [...]` | Those permissions, on everything |

`role` cannot be combined with the others or with `role_bindings`.

### Super administrators {#privileged-configuration-and-credentials}

Only a super administrator can:

- export and import the configuration;
- create, edit or clone command and Docker monitors, which run on the server;
- change the analytics script of a status page;
- send a [saved credential](api-guide.html#stored-credentials) to a new destination without entering it again.

Use such a key for administration only.
{: .note}

## Scopes {#how-bindings-combine}

A scope is `all: true`, or a list of `monitor_ids`, `group_ids` or both. A group covers the monitors in it now, so moving a monitor changes who can reach it.

A key with several bindings gets all of them, but each role counts only on its own monitors. Seeing monitor 10 and editing monitor 20 does not add up to editing monitor 10.

### What can be scoped {#which-resources-can-be-scoped}

Only `monitors`, `diagnostics`, `incidents`, `sla`, `request_logs`, `notification_history` and `maintenance`. A role with any other permission needs `scope: {all: true}`, so put those in a role of their own.

A maintenance window needs permission on every monitor it covers.

## Permissions {#permissions}

Write `resource.action`. `resource.write` gives every action of that resource except `read`. There are no wildcards.

| Resource | Actions |
| --- | --- |
| `monitors` | `read`, `create`, `update`, `delete`, `pause`, `resume`, `status`, `clone`, `assign` |
| `diagnostics` | `read` |
| `incidents` | `read`, `acknowledge`, `resolve`, `severity`, `delete` |
| `maintenance` | `read`, `create`, `update`, `delete`, `toggle` |
| `sla` | `read` |
| `request_logs` | `read` |
| `notification_history` | `read` |
| `notifications` | `read`, `create`, `update`, `delete`, `test` |
| `escalation_policies` | `read`, `create`, `update`, `delete` |
| `on_call` | `read`, `create`, `update`, `delete`, `override` |
| `groups`, `tags`, `proxies`, `agents` | `read`, `create`, `update`, `delete` |
| `status_pages` | `read`, `create`, `update`, `delete` |
| `subscribers` | `read`, `delete` |
| `audit`, `settings` | `read` |
| `database` | `read`, `maintain` |
| `metrics` | `read` |

- A permission never implies another. Editing in the web interface needs `read` too.
- To sign in to the web interface, a key must be able to read at least one page.
- Something a key may not see looks as if it does not exist: the API answers 404.
- `metrics.read` shows the names of all monitors, whatever the key's scopes.

<span id="api-and-web-behavior"></span>

## Response contents and errors {#diagnostic-access}

Check errors, response bodies and headers can hold private data, so they need `diagnostics.read` besides `monitors.read` or `incidents.read` on the same monitor. Of the built-in roles only `administrator` has it. Without it, a key sees that a check failed, but not why. [Diagnostic fields](api-guide.html#diagnostic-fields) lists what is hidden.

`monitors.update` includes changing [assertions](monitors.html#assertions) and expected values. Whether a check passes tells something about the response, so give it only to people who may know what the target answers.

Saved passwords and tokens are never shown to anyone.

## Monitors and what they use {#creation-cloning-and-moving-monitors}

| To | A key needs |
| --- | --- |
| Create a monitor in a group | `monitors.create` on that group |
| Create a monitor without a group | `monitors.create` on everything |
| Use a channel, tag, proxy, agent or escalation policy | `monitors.assign`, and `read` on that resource |
| Replace the token of an agent | `agents.update`, and `monitors.update` and `monitors.assign` on every monitor assigned to it |
| Move a monitor to another group | `monitors.update` and `monitors.assign` on both groups, and `groups.read` |
| Clone a monitor | `monitors.read` and `monitors.clone` on it, `monitors.clone` on its group, and what its channels and other links need |
| Publish a monitor on a status page | `monitors.read` on it, and `incidents.read` when incidents are shown |
{: .stacked}

A key limited to `monitor_ids` cannot create monitors.
