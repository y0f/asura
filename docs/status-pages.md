---
title: "Status pages"
description: "Publish service availability with Asura status pages. Configure monitor groups, branding, password protection and subscriber notifications."
permalink: "/status-pages.html"
---

# Status pages {#status-pages}

A status page shows your users which services work, their uptime over 7, 30 and 90 days, recent incidents and the days with problems. Visitors need no account.

## Create a page {#creating-a-status-page}

1. Under **Status pages**, click **New status page**.
2. Enter a title and a URL. With `status`, the page is at `/status` below your Asura address.
3. **Add** the monitors to show.
4. Turn on **Public** and save.

<span id="monitor-assignment"></span>

Monitors with the same **Group** appear under one heading. Paused monitors do not appear.

Visitors see the names of the monitors, their status and uptime, and when incidents began and ended. They never see targets, settings or the cause of an incident.

## Planned maintenance {#maintenance}

To announce [maintenance](monitors.html#maintenance), turn on **Show on status pages** in its window. Every page with one of its monitors that is not paused then shows the window's name and times, from 24 hours before the start until the end. Manual maintenance appears while it is on, without times.

Monitors that fail during maintenance still show as an outage, but their checks do not count towards uptime.

## Password {#password-protection}

Set a password under **Access**. A visitor who enters it stays signed in for seven days. Changing the password signs everybody out.

## Branding {#branding}

Under **Appearance**:

| Field | Notes |
| --- | --- |
| Logo URL, Favicon URL | An `https://` URL, or a path on your Asura server that starts with `/` |
| Header HTML | Text, links and images, up to 5,000 characters. Scripts and forms are removed |
| CSS | Up to 10,000 characters. Imports, at-rules, `url()` and other functions that load images are removed |

### Custom CSS {#custom-css}

The page follows the visitor's light or dark setting, so give a background a colour for each:

```css
.status-overall { border-width: 2px; }
html[data-theme="light"] .status-overall { background: #eff6ff; }
html[data-theme="dark"] .status-overall { background: #172033; }
```

These classes name the parts of the page:

| Class | Part |
| --- | --- |
| `status-container` | The whole page |
| `status-header`, `status-logo` | Title, description and logo |
| `status-overall` | The current state of all services |
| `status-maintenance` | The planned maintenance |
| `status-group` | A group of services |
| `status-service`, `status-service-name` | The row and the name of a service |
| `status-state` | The state of a service or incident |
| `status-incidents`, `status-incident` | The incidents, and one of them |
| `status-history` | The days with problems |
| `status-subscribe` | The subscription form |
| `status-footer` | The links at the bottom |

## Subscriptions {#subscriptions}

Visitors can get an email or webhook when an incident opens or is resolved, once you [turn this on](configuration.html#subscriptions). Email also needs a mail server there; without one, the form asks only for a webhook. A page that does not list incidents takes no subscriptions.

Email subscribers must confirm within 24 hours, through a link in their mail. Every later email has a link to unsubscribe, which keeps working when you turn subscriptions off. Webhook URLs must use HTTPS. When a server does not answer within 10 seconds three times in a row, Asura tries it once a minute until it does. A page accepts 10,000 subscribers.

To see who is subscribed, or to remove somebody, edit the page and go to **Subscribers**. The list needs the permission `subscribers.read`, and removing also `subscribers.delete`. A webhook has a number there, because its URL can hold a token.

A webhook receives JSON with `event`, `status_page`, `monitor`, `incident`, `timestamp` and `delivery_id`. It can [arrive twice](notifications.html#webhook-repeats).

For a page at `/status`, there is also an RSS feed at `/status/rss`.

## JSON {#public-json-api}

<span id="admin-rest-api"></span><span id="create-update-body"></span>

Every public page is also available as JSON, without an API key:

```sh
curl https://monitor.example.com/api/v1/status-pages/1/public
```

For a page with a password, add the header `X-Status-Page-Password`.

**JSON API** (`api_enabled`) does two other things: it keeps the JSON available while the page itself is not public, and it lets programs subscribe through the API. To hide the JSON, turn off both switches.

The [API reference](api.html#status-pages) covers the response, and managing pages.
