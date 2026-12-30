# Asura

Asura is a self-hosted uptime monitor for Linux: a Go server with an embedded web interface (templ, HTMX, Alpine.js, Tailwind), SQLite or PostgreSQL, and a small agent that checks from other locations.

`docs/architecture.md` shows how the parts fit together. Every change a user can make goes through `internal/app`, which both the API (`internal/api`) and the web interface (`internal/web`) call. `internal/apidocs/openapi.yaml` is the API contract and the source of the API reference.

## Commands

- Check everything: `make check lint`
- Test with the race detector: `make test`
- Test PostgreSQL: `go test -tags postgres ./internal/storage` (needs `ASURA_TEST_POSTGRES_DSN`, a disposable server)
- Rebuild templates and CSS: `make generate css`. Commit the result, and never edit `*_templ.go` or `tailwind.css` by hand.
- Build and check the docs: `make docs-check`

## Conventions

- Match the neighbouring code. Prefer the standard library; a new dependency needs a reason and a licence review.
- Write direct, idiomatic Go: short functions, clear names, no speculative interfaces. Comment only a *why* the code cannot show.
- Handlers parse the request and write the response. Validation, permissions, audit and the write itself belong in `internal/app`, so the API and the web interface cannot drift apart.
- Check a permission on the object, in the transaction that changes it. Hiding a button is not authorization.
- Never return, log or render a stored credential. When an edit leaves one out, keep it.
- A failed read is an error, never an empty result.
- SQL must work on SQLite and PostgreSQL. Never edit a migration that a release contains.
- A bug fix comes with a test that failed before it.
- Title a pull request `type(scope): what it does`, as `CONTRIBUTING.md` explains, and leave `CHANGELOG.md` to the release.
- Pushing a `v*` tag publishes a release. Only do it when a maintainer asks, and never move a tag.

## Skills

`.claude/skills/<name>/SKILL.md` holds the steps for one kind of work. Read the one that fits before you start: `changing-the-api`, `changing-the-database`, `adding-a-monitor-type` (also notification channels), `building-the-interface`, `testing-asura`, `upgrading-asura` (a running installation) and `releasing`.
