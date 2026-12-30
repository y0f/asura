---
name: changing-the-api
description: Adds or changes Asura API operations, with their permissions, errors and OpenAPI contract. Use when editing internal/api, internal/app, internal/server/api_routes.go or openapi.yaml.
---

# Changing the API

An operation has five parts. The tags are a small example of each.

1. **Contract:** `internal/apidocs/openapi.yaml`. List the permissions in `x-permissions`, and give every field a description and an example.
2. **Service:** `internal/app/tags.go`. Validate, write, audit. Return `inputError` for bad input and `StoreError` for a failed store call, which decide the HTTP status.
3. **Handler:** `internal/api/tags.go`. Decode, call the service, write the response.
4. **Route:** `apiRoutes` in `internal/server/api_routes.go`, with the same permissions as the contract.
5. **Test:** `TestResponsesMatchSpecification` in `internal/server/api_contract_test.go`, which calls every operation and compares the response with the contract.

If a page offers the same action, call the same service from `internal/web`.

## Rules

- v1 is stable: add fields, but never rename, remove or retype one.
- Existing clients do not send a new field. Where an update replaces the whole object, say in the contract what leaving the field out does.
- A list is `[]`, never `null`. Use `listing` or `pageListing`.
- Limit a read to what the key may see by passing `actor(r).MonitorAccess("monitors.read")` to the query. Filtering afterwards leaks counts and pages.
- An object the key may not see is a 404, not a 403.
- After a write, `writeSaved` returns the object only to a key that may read it.
- Parse query parameters with `httputil.NewQuery`, which rejects bad values with a 400.

## Verify

```sh
go test ./internal/apidocs ./internal/app ./internal/api ./internal/server
make docs-check    # needs Ruby, see docs/README.md
```
