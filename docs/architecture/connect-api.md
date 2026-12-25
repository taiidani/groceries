# Connect API

The API contract is defined in Protobuf under `proto/groceries/v1/` and served
over [Connect](https://connectrpc.com/) by `internal/api`.
The iOS client and the Obsidian plugin use code generated from the same files.

```mermaid
graph LR
    Proto[proto/groceries/v1] -->|buf generate| Go[gen/go]
    Proto -->|buf generate| Swift[gen/swift]
    Proto -->|buf generate| JS[gen/js]
    Go --> API[internal/api]
```

Generated Go code in `gen/go` is committed so Go tooling (such as `go mod tidy` and Renovate) works on a clean checkout; other client outputs under `gen/` are gitignored.
Run `mise run generate:proto` after editing a `.proto` file; `mise run lint:proto` verifies that `gen/go` matches `proto/`.

## Services

| Service | Purpose |
|---------|---------|
| `AuthService` | Exchange an Authelia access token for an API token, log out, fetch the current user |
| `ItemService` | List, create, get, update and delete items |
| `ListService` | Read the shopping list, add, update and remove entries, finish shopping |
| `CategoryService` | Read-only category browsing |
| `StoreService` | Read-only store browsing |

Procedures are served at `/groceries.v1.<Service>/<Method>`.

## Authentication

A unary interceptor in `internal/api` reads the `Authorization: Bearer` header and resolves it through `internal/authz`.
`AuthService.Login` is the only exempt procedure.
Failures return `UNAUTHENTICATED`.

## Handlers

Handlers in `internal/api/rpc_*.go` are thin, like the HTMX handlers.
They validate the request shape, call `internal/service`, and map the result to a Connect error.

| Service error | Connect code |
|---------------|--------------|
| `ErrValidation` | `INVALID_ARGUMENT` |
| `ErrNotFound` | `NOT_FOUND` |
| `ErrConflict` on delete | `FAILED_PRECONDITION` |
| `ErrConflict` on adding a list entry | `ALREADY_EXISTS` |

IDs are `int64` on the wire.
The database uses `int32`, so values outside that range are rejected with `INVALID_ARGUMENT`.

## Changing the API

1. Edit the `.proto` file and run `mise run lint:proto`.
2. Regenerate with `mise run generate:proto`.
3. Implement the handler in `internal/api/rpc_<domain>.go`, delegating to the service.
4. Update the clients.

Partial updates use `optional` fields, not field masks.
