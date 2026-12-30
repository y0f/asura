# Contributing

- **Report a bug.** Search the [open issues](https://github.com/y0f/asura/issues)
  first, then use the bug form. One problem per issue.
- **Suggest a feature.** Open an issue before you write a large feature or
  change how something existing behaves.
- **Report a vulnerability.** Never in public. Follow [SECURITY.md](SECURITY.md).
- **Send a small fix.** Go ahead, no issue needed.

## Set up

You need Go 1.27.5 (1.26.12 is the oldest supported) and the
[Tailwind 4.2.1 standalone CLI](https://github.com/tailwindlabs/tailwindcss/releases/tag/v4.2.1),
saved as an executable named `tailwindcss` in the repository root. No Node.

Make a `config.yaml` as shown in
[getting started](docs/getting-started.md#build-and-run-locally). Then run this,
which rebuilds and restarts Asura on every change, and sign in at
<http://localhost:8090>:

```sh
make dev
```

## Make a change

[AGENTS.md](AGENTS.md) lists the project's rules. They apply to everyone. The
[architecture guide](docs/architecture.md) shows how the parts fit together.

Edit sources, never generated files. `make generate css` rebuilds the templates
and stylesheet; commit the result. CI fails when they differ.

## Test it

| You changed | Run |
| --- | --- |
| Anything | `make check`, then `make lint test` before opening a pull request |
| SQL, migrations or storage | The [PostgreSQL tests](#postgresql) too |
| Documentation or `openapi.yaml` | `make docs-check` ([setup](docs/README.md)) |
| Check types, channels or the README pictures | `make readme-art` |
| Scripts or the installer | `bash scripts/test-install.sh` and the other `scripts/test-*.sh` |
| Dependencies | `make notices notices-check` ([details](licenses/README.md)) |

`make test` uses the race detector, which needs a C compiler. Do not disable it
or lengthen a timeout to hide a blocked test.

For the interface, look at it: empty, full and failed states, light and dark,
a phone and a desktop, with a keyboard, as a key with few permissions.

### PostgreSQL

Start a disposable PostgreSQL 18 server. The tests create and drop databases
and a role, so never point them at one you care about.

```sh
export ASURA_TEST_POSTGRES_DSN='postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable'
go test -tags postgres -race ./internal/storage -run '^TestPostgres'
```

## Open a pull request

- **One coherent change.** Split independent parts, and say what depends on what.
  Keep changes to security, concurrency and the database small.
- **Name the branch** `type/short-name`, such as `fix/websocket-large-reply`.
- **Write the title** as `type(scope): what it does`, in the imperative and at
  most 72 characters. It becomes the commit on `main`, and CI checks it.
- **Fill in every part of the template:** what, why, tests and what someone who
  runs Asura will notice.
- **Leave `CHANGELOG.md` alone.** Maintainers write it at release time.
- **Keep "Allow edits by maintainers" on**, so that we can fix small things.
- **Overlapping work:** the earliest pull request goes first. Check the
  [open ones](https://github.com/y0f/asura/pulls) before you start.
- **Check the licence** of any code you bring in.

| Type | For |
| --- | --- |
| `feat` | Something new for the people who run Asura |
| `fix` | A bug or a vulnerability |
| `perf` | The same result, faster or with less |
| `refactor`, `test`, `docs` | No change in behaviour |
| `build`, `ci`, `deps`, `chore` | Tooling, dependencies and releases |

The scope is the Go package or part you changed, such as `checker`, `web`,
`api`, `storage`, `notifier` or `agent`. Leave it out when there is no single one. Add `!` before the colon when an upgrade needs action.

A pull request is merged when every check is green and every review comment is
fixed or answered.

Your contribution is licensed under the [MIT License](LICENSE).

## Release

For maintainers.

1. Add a `## vX.Y.Z` section to [CHANGELOG.md](CHANGELOG.md). It becomes the
   release notes: one line for each change that a user notices.
2. Push a tag such as `v4.2.0` or `v4.2.0-rc.1`. Its major version must match
   `go.mod`.

The release workflow runs every check, uploads the binaries, checksums, SBOMs
and attestations to a draft, pushes the container image, and only then publishes
the release. If it fails for a reason outside the repository, rerun the failed
jobs. Otherwise delete the draft, fix it on `main` and release the next patch
version. Never move a tag.

A prerelease uses the notes of its final version and does not move `latest`.

To verify a download:

```sh
sha256sum --check --ignore-missing checksums.txt
gh attestation verify asura-linux-amd64 --repo y0f/asura
```
