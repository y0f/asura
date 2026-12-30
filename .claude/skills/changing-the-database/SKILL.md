---
name: changing-the-database
description: Writes migrations and queries for Asura's SQLite and PostgreSQL storage. Use when changing a table, column, index or query in internal/storage.
---

# Changing the Database

## Migrations

Never edit a migration that a release contains, because installations have already run it. One that is not released yet can still change in place. This prints the version of the last release:

```sh
git show "$(git describe --tags --abbrev=0):internal/storage/migrations.go" | grep 'schemaVersion ='
```

A new version needs all of these:

| File in `internal/storage` | Change |
| --- | --- |
| `migrations.go` | Append to `migrations`, raise `schemaVersion`, and apply the change to `schema`, which creates new databases |
| `postgres_migration_<version>.sql` | The PostgreSQL migration |
| `postgres.go` | Embed it, append to `postgresMigrations`, raise `postgresBaselineVersion` |
| `postgres_schema.sql` | The same change for new PostgreSQL databases |

If the column holds configuration, export and import must carry it too, or a move to another server loses it: both directions in `internal/app/configuration_format.go`, and the `INSERT` in `sqlite_configuration_write.go`, or in `sqlite_monitors.go` for a monitor. Cover it in `configuration_format_test.go` and `configuration_test.go`.

Tests upgrade old databases from `testdata` and compare them with a new one. Without `ASURA_TEST_POSTGRES_DSN` the PostgreSQL half is skipped, so a pass says nothing about it.

## Queries

- Bind every value with `?`; the PostgreSQL build rewrites the placeholders. Choose a sort column from a fixed list.
- Write through `writeDB`, in one transaction with everything that must be saved together: the relations, and the alert that the change causes.
- Check access inside that transaction. A `SELECT` before it can be out of date by the time of the write.
- Where the two databases differ, use or add a method of `sqlDialect` in `sql_fragments.go`, such as `s.readDB.dialect.noCase("name")`.
- Check `rows.Err`, or a failed read looks like a short list.

## Verify

The PostgreSQL tests create and drop databases and a role, so give them a server of their own:

```sh
go test ./internal/storage

docker run -d --rm --name asura-pg -e POSTGRES_PASSWORD=test -p 127.0.0.1:5432:5432 postgres:18
until docker exec asura-pg pg_isready -h 127.0.0.1; do sleep 1; done
export ASURA_TEST_POSTGRES_DSN='postgres://postgres:test@127.0.0.1:5432/postgres?sslmode=disable'
go test -tags postgres ./internal/storage
docker stop asura-pg
```
