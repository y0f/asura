---
name: testing-asura
description: Writes tests for Asura with the standard library, a real database and local servers. Use when adding or changing a _test.go file, or fixing a bug.
---

# Testing Asura

Test what a user or an API client can observe, through the real store. Do not mock the database or assert on private state. For a bug, write the test first and watch it fail.

## Where

| Testing | Package | Start from |
| --- | --- | --- |
| API status codes, bodies, permissions | `internal/server` | `newContract`, whose `call` also checks each response against `openapi.yaml` |
| A web handler or form | `internal/web` | `testWebHandler` |
| A page's markup | `internal/web/views` | `render_test.go` |
| A shared operation | `internal/app` | `newTestApp` |
| A query or migration | `internal/storage` | `testStore`; shared cases also run on PostgreSQL |
| A check | `internal/checker` | `httptest` or a local listener |
| An alert | `internal/notifier` | `newRecorder`, a server that keeps what it receives |

## What an endpoint needs

- No key: 401.
- A key without the permission: 403.
- An object the key may not see: 404, and missing from lists and counts.
- Bad input: 400 with the right `code`.
- Success: the response, and what the database holds afterwards.

## Time and concurrency

Never sleep to wait for something. Use `testing/synctest` for timers, and a channel for work in another goroutine. Give every wait a deadline. A test that blocks or races has found something: do not lengthen its timeout or turn off the race detector.

## Run

While you work, run one test with `go test ./internal/storage -run TestName -count=1`. Before you finish, run `make check lint`, and `make test` for the race detector, which needs a C compiler.
