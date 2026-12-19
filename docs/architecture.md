# Architecture

This is a feature-based modular monolith. The API can start without PostgreSQL, Redis, or MinIO. Each enabled integration contributes a readiness check. The users routes require an enabled database, a non-nil pool and migration 000001. Authentication also requires 000002. User reads include users.email_verified_at directly. Users without credentials are included.

The [auth module](authentication.md) follows the same flat structure. Its PostgreSQL adapter uses generated [auth queries](../internal/platform/postgres/queries/auth.sql) and transaction-bound queries for session creation and password changes. In staging and production the users module is omitted unless auth is enabled. With auth enabled only administrators can use the management routes.

## Ownership and startup

| Location | Responsibility |
| --- | --- |
| [cmd/api](../cmd/api/main.go) | Load configuration, set up logging, translate process signals to context cancellation, and set the exit code after cleanup. |
| [internal/app](../internal/app/app.go) | Open telemetry and enabled resources. Start HTTP, drain requests on cancellation, then release resources in reverse order, even on partial startup failure. |
| [server/wiring.go](../internal/server/wiring.go) | Borrow clients, assemble repositories, services, handlers, and readiness checks. The caller retains ownership. |
| [server/server.go](../internal/server/server.go) | Configure Gin, middleware, health, optional metrics, Swagger, routes, and HTTP timeouts. |

Each resource is closed by its owner. Handlers and repositories never close a shared pool. The application attempts a graceful HTTP shutdown before releasing dependencies. If the shutdown deadline expires, it forces the HTTP server closed.

## Following a request

Each feature uses one flat Go package. Separate files keep the domain rules and repository contract independent of transport and database types. The package as a whole compiles the HTTP and PostgreSQL adapters too.

For GET /api/users/{id}, request middleware assigns the request ID. The handler passes the request context and ID to the service. The service checks the UUID before asking the repository for a user. The adapter runs one sqlc query with the soft-delete predicate and converts the row to a domain user. The handler converts that user to the public DTO. A malformed ID yields 400 and a missing or soft-deleted record yields 404.

| File under [users](../internal/modules/users) | Boundary |
| --- | --- |
| entity.go | Domain data, input normalization, filter defaults, and pagination metadata. |
| errors.go | Domain errors and field-level validation failures. |
| service.go | Rules shared across callers. No Gin, HTTP response types, pgx, or generated models. |
| repository.go | Operations required by the service, expressed in domain types. |
| postgres.go | Map sqlc parameters and records, preserve causes for internal diagnostics and classify known database errors. |
| dto.go and handler.go | Strict JSON decoding, DTO conversions, routing and translation of errors to the [HTTP contract](openapi.yaml). |

JSON responses always include success. On success, data contains a resource, a list with top-level meta, or a confirmation object with message. On failure, error contains code, message and request_id, with optional details for validation or checks for readiness. Unknown routes and unsupported methods follow the same format. See [OpenAPI](openapi.yaml). Clients previously expecting 204 for actions such as DELETE must now handle 200 with JSON. CORS preflight still uses 204. Metrics, redirects and Swagger assets keep their native formats.

PATCH uses pointers so an omitted field remains unchanged and an explicit false is applied. A list with no matches returns an empty array. Validation errors include field details, and client errors carry the same request ID as the response header. Unexpected driver details stay out of the response.

## Adding a module

For a hypothetical projects feature, start with the rules and build outwards.

1. Define Project and the required inputs in internal/modules/projects/entity.go. Define only the repository operations the service needs. Exercise the rules with a fake in the same package.
2. Add a versioned migration and parameterized queries under internal/platform/postgres/queries. Run make sqlc and implement the adapter in projects/postgres.go. Keep generated records inside this adapter.
3. Add DTOs and handlers in projects/dto.go and projects/handler.go. Register paths relative to the /api group. Map known errors with errors.Is or errors.As and keep internal details in logs.
4. Assemble the module in server/wiring.go and register the enabled handler in server/server.go. Add contract tests and an isolated integration test beside the module. Update OpenAPI and Swagger annotations.
5. Keep pagination and validation local until a second module actually shares their rules. Use internal/shared for common behavior and internal/platform for external clients.

## Atomic operations

Use postgres.WithQueries inside a persistence adapter when multiple changes must succeed together. Pass the callback context to every query and use only the supplied transaction-bound queries. Return the first error. Do not retain the queries beyond the callback. Use postgres.WithTx when raw pgx operations are necessary. Cancellation before commit triggers rollback with a separate bounded cleanup context.

Single reads use the pool directly. No extra transaction is introduced for GET by ID. The [PostgreSQL integration tests](../internal/platform/postgres/integration_test.go) exercise both immediate and deferred constraint failures.

## Verification

Run `go test ./internal/modules/users -run TestServiceWithoutAdapters` to exercise the service with a fake repository. Run go test ./... for the full suite. Configure TEST_DATABASE_URL with a dedicated test database for [integration tests](testing.md) and the [read benchmark](testing.md#postgresql-read-benchmark). Integration tests use temporary schemas and remove them before closing the administrative connection.
