# Asura

Asura is a self-hosted uptime monitor for Linux: a Go server with an embedded web interface (templ, HTMX, Alpine.js, Tailwind), SQLite or PostgreSQL, and a small agent that checks from other locations.

## Project Layout

- `cmd/asura`, `cmd/asura-agent` — The server and the agent.
- `internal/checker` — One checker per monitor type. `internal/monitor` schedules the checks and processes the results.
- `internal/notifier` — One sender per notification channel, and the worker that delivers saved alerts.
- `internal/storage` — SQL, schemas and migrations for both databases.
- `internal/app` — Every change a user can make. The API and the web interface both call it.
- `internal/api`, `internal/web` — HTTP handlers. Routes are in `internal/server`.
- `internal/apidocs/openapi.yaml` — The API contract and the source of the API reference.
- `internal/web/views`, `web/` — Templates, styles and scripts.
- `docs/` — The public documentation site.

## Commands

- Check everything: `make check lint`
- Test with the race detector: `make test`
- Test PostgreSQL: `go test -tags postgres ./internal/storage` (needs `ASURA_TEST_POSTGRES_DSN`)
- Rebuild templates and CSS: `make generate css`
- Build and check the docs: `make docs-check`

## Conventions

- Read the neighbouring code first and match it. Prefer the standard library; a new dependency needs a reason and a licence review.
- Write direct, idiomatic Go: short functions, clear names, no speculative interfaces. Comment only a *why* the code cannot show.
- Handlers parse the request and write the response. Validation, permissions, audit and the write itself belong in `internal/app`, so the API and the web interface cannot drift apart.
- Check a permission on the object, in the transaction that changes it. Hiding a button is not authorization.
- Never return, log or render a stored credential. When an edit leaves one out, keep it.
- A failed read is an error, never an empty result.
- Test with the standard library, a real temporary database and a table of cases. A bug fix comes with a test that failed before it.

## Skills

Load the skill under `.claude/skills/` when working on these areas:

- `changing-the-api` — Operations, permissions, errors and the OpenAPI contract.
- `changing-the-database` — Migrations and queries for SQLite and PostgreSQL.
- `adding-a-monitor-type` — A new check or notification channel, from the protocol to the form.
- `building-the-interface` — Pages, forms, styles and scripts, and how to look at the result.
- `testing-asura` — What to test, where, and with which helpers.
- `upgrading-asura` — A running installation: backup, upgrade, check, roll back.
- `releasing` — Changelog, version and tag.
