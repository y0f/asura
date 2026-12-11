---
name: changing-the-database
description: Writes migrations and queries for Asura's SQLite and PostgreSQL storage. Use when changing a table, column, index or query in internal/storage.
---

# Changing the Database

## Migrations

Never edit a migration that a release contains; until then, change it in place. This prints the version of the last release:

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

```go
{
	version: 43,
	sql:     `ALTER TABLE tags ADD COLUMN description TEXT NOT NULL DEFAULT ''`,
},
```

Tests upgrade old databases from `testdata` and compare them with a new one, so a missed step fails. Without `ASURA_TEST_POSTGRES_DSN` the PostgreSQL half does not run.

## Queries

- Bind every value with `?`; the PostgreSQL build rewrites the placeholders. Choose a sort column from a fixed list.
- Write through `writeDB`. Use one transaction for a change and everything that must be saved with it: its relations, and the alert it causes.
- Check access inside that transaction. A `SELECT` before it can be out of date by the time of the write.
- Keep SQL that both databases accept. Where they differ, use or add a method of `sqlDialect` in `sql_fragments.go`:

  ```go
  query := "SELECT id FROM tags ORDER BY " + s.readDB.dialect.noCase("name")
  ```

- Check `rows.Err`, or a failed read looks like a short list.

## Verify

```sh
go test ./internal/storage

docker run -d --rm --name asura-pg -e POSTGRES_PASSWORD=test -p 127.0.0.1:5432:5432 postgres:18
until docker exec asura-pg pg_isready -h 127.0.0.1; do sleep 1; done
export ASURA_TEST_POSTGRES_DSN='postgres://postgres:test@127.0.0.1:5432/postgres?sslmode=disable'
go test -tags postgres ./internal/storage
docker stop asura-pg
```
