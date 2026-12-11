---
name: changing-the-api
description: Adds or changes Asura API operations, including permissions, errors and the OpenAPI contract. Use when editing internal/api, internal/app, internal/server/api_routes.go or openapi.yaml.
---

# Changing the API

## Steps

1. **Contract.** Edit `internal/apidocs/openapi.yaml`. List the required permissions in `x-permissions` and give every field a description and an example.
2. **Service.** Put the change in `internal/app`: validate, write, audit. Return `inputError` for bad input and `StoreError` for a failed store call; `httputil.StatusOf` turns them into a status.
3. **Handler.** Decode, call the service, write the response.
4. **Route.** Add it to `apiRoutes` in `internal/server/api_routes.go` with the same permissions as the contract.
5. **Web interface.** If a page offers the same action, call the same service from `internal/web`.
6. **Test.** Add the operation to `TestResponsesMatchSpecification` in `internal/server/api_contract_test.go`. It calls every operation and fails on any field the contract does not list.

```go
// internal/app/tags.go
func (s *Tags) Create(ctx context.Context, actor Actor, tag *storage.Tag) error {
	if err := validate.ValidateTag(tag); err != nil {
		return inputError(err)
	}
	if err := s.Store.CreateTag(ctx, tag); err != nil {
		return StoreError(err, "tag not found", "failed to create tag")
	}
	s.audit.record(ctx, actor, "create", tagEntity, tag.ID, "")
	return nil
}

// internal/api/tags.go
func (h *Handler) CreateTag(w http.ResponseWriter, r *http.Request) {
	var tag storage.Tag
	if !h.decode(w, r, &tag) {
		return
	}
	if err := h.app.Tags.Create(r.Context(), actor(r), &tag); err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusCreated, actor(r).Can("tags.read"), tag.ID, tag)
}
```

## Rules

- v1 is stable: add fields, but never rename, remove or retype one.
- A list is `[]`, never `null`. Use `listing` or `pageListing`.
- Limit a read to what the key may see by passing `actor(r).MonitorAccess("monitors.read")` to the query. Filtering afterwards leaks counts and pages.
- An object the key may not see is a 404.
- The routes and their permissions must match the contract; `TestRoutesMatchSpecification` compares them.
- Parse query parameters with `httputil.NewQuery`, which rejects bad values with a 400.

## Verify

```sh
go test ./internal/apidocs ./internal/api ./internal/server
make docs-check    # needs Ruby, see docs/README.md
```
