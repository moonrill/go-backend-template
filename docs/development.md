# Development

[README](../README.md) · [Architecture](#architecture) · [Creating a module](#creating-a-module) · [Database](#database) · [Testing](#testing)

## Architecture

This is a feature-based modular monolith. The API can start without PostgreSQL, Redis, or MinIO. Each enabled integration contributes a readiness check. The users routes require an enabled database, a non-nil pool and migration 000001. Authentication also requires 000002. User reads include users.email_verified_at directly. Users without credentials are included.

The [auth module](features.md#authentication-and-authorization) follows the same flat structure. Its PostgreSQL adapter uses generated [auth queries](../internal/platform/postgres/queries/auth.sql) and transaction-bound queries for session creation and password changes. In staging and production the users module is omitted unless auth is enabled. With auth enabled only administrators can use the management routes.

### Ownership and startup

| Location | Responsibility |
| --- | --- |
| [cmd/api](../cmd/api/main.go) | Load configuration, set up logging, translate process signals to context cancellation, and set the exit code after cleanup. |
| [cmd/worker](../cmd/worker/main.go) | Process [queued email](features.md#queue) independently of the API. |
| [internal/app](../internal/app/app.go) | Open telemetry and enabled resources. Start HTTP, drain requests on cancellation, then release resources in reverse order, even on partial startup failure. |
| [server/wiring.go](../internal/server/wiring.go) | Borrow clients, assemble repositories, services, handlers, and readiness checks. The caller retains ownership. |
| [server/server.go](../internal/server/server.go) | Configure Gin, middleware, health, optional metrics, Swagger, routes, and HTTP timeouts. |

Each resource is closed by its owner. Handlers and repositories never close a shared pool. The application attempts a graceful HTTP shutdown before releasing dependencies. If the shutdown deadline expires, it forces the HTTP server closed.

### Following a request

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

Keep validation and pagination in the module until multiple features share the same rules. Put common HTTP behavior under `internal/shared` and infrastructure clients under `internal/platform`. Map domain errors in the handler. See [creating a module](#creating-a-module) for an example.

### Redis and object storage

Enable integrations separately using the [local setup](getting-started.md#optional-services). Disabled clients make no startup calls and have no readiness checks. An enabled dependency must be reachable at startup. Readiness returns 503 on connection failure without revealing credentials.

#### Redis

Use `REDIS_ENABLED=true` and a `REDIS_URL` reachable from the API. Use `rediss://` for TLS. Compose binds Redis to localhost on port 6379. For durable storage, configure persistence and mount a volume at `/data`. Keep remote instances private and isolate deployments. Redis can provide [session storage](features.md#upgrade-and-session-policy) or [shared rate limits](features.md#http-boundaries). Enabling the client alone does not select either option.

Inject [redis.NewCache](../internal/platform/redis/cache.go) into the module that needs it. Pass the request context to `Set`, `Get`, `Delete` and `TTL`. Set a bounded TTL. Strings and byte slices are stored directly, other values as JSON. Handle `redis.ErrCacheMiss` separately from connection errors.

#### MinIO

Set `MINIO_ENABLED=true` and configure the endpoint, bucket, region, TLS and credentials using the [configuration table](getting-started.md#configuration). Compose stores objects in the `minio_data` volume. The local S3 API uses port 9000 and the console uses 9001. Use service DNS inside Docker. A signed URL must also resolve from the consuming client. Keep buckets private and use separate production credentials.

Inject [minio.Storage](../internal/platform/storage/minio/storage.go) for put, get, stat, delete and signed GET or PUT operations. Close returned readers and use a short expiry. See [private files](features.md#files) for the upload, ownership and cleanup flow.

### Atomic operations

Use postgres.WithQueries inside a persistence adapter when multiple changes must succeed together. Pass the callback context to every query and use only the supplied transaction-bound queries. Return the first error. Do not retain the queries beyond the callback. Use postgres.WithTx when raw pgx operations are necessary. Cancellation before commit triggers rollback with a separate bounded cleanup context.

Single reads use the pool directly. No extra transaction is introduced for GET by ID. The [PostgreSQL integration tests](../internal/platform/postgres/integration_test.go) exercise both immediate and deferred constraint failures.

Run `go test ./internal/modules/users -run TestServiceWithoutAdapters` to exercise the service with a fake repository. See [testing](#testing) for the integration suite.

## Creating a module

Use a fresh checkout or [initialize a project](getting-started.md#getting-started) first. From the root, preview the files and review the generated SQL before migrating.

~~~sh
go run ./tools/generator --module projects --migration --query --dry-run
go run ./tools/generator --module projects --migration --query
sqlc generate
go test ./internal/modules/projects
~~~

The equivalent Make commands are `make generate module=projects args="--migration --query"` and `make sqlc`. Use a lowercase package name, e.g. `projects`. Existing modules, conflicting targets, duplicate migration versions and incomplete migration pairs stop generation before writing.

The generator creates a flat package under `internal/modules/projects` with an entity, response DTO, errors, repository interface, PostgreSQL adapter, service, handler and tests. It implements a list operation. Add writes, pagination and business rules as needed.

- `--migration` adds the next up/down pair and an integration test. Without it, provide a compatible table with UUID `id` and `owner_id` plus text `name`.
- `--query` adds a query in `internal/platform/postgres/queries` and uses the sqlc adapter. Regenerate after schema or query changes. Without this flag the adapter runs the same SQL through pgx directly.
- Apply migrations to a [test database](#testing) and run `go test -count=1 ./...`. The example tests verify the foreign key, owner isolation and deletion. Inactive or soft-deleted owners do not appear in results. Hard deletion cascades to owned rows. Review that policy before deploying.

### Register the route explicitly

The generator leaves route registration and permissions to you. In `internal/server/wiring.go` import the path from `go.mod` followed by `/internal/modules/projects`. Inside `if cfg.Security.Enabled`, immediately after `a.RegisterRoutes(api)`, add

~~~go
projectService := projects.NewService(projects.NewRepository(dep.DB))
projects.NewHandler(projectService, auth.CurrentUserID).
    RegisterRoutes(api.Group("", a.Require))
~~~

Enable [authentication](features.md#authentication-and-authorization) and restart. `GET /api/projects` requires a session. Both roles see only their own rows. The owner comes from the session even if a caller sends `?owner_id=...`. For an admin-only route add `auth.Admin` after `a.Require`. Cross-owner access needs a separate explicit authorization rule and query.

Add Swagger annotations to the handler and update `docs/openapi.yaml` for the routes you choose to expose. [Regenerate Swagger](getting-started.md#regenerate-documentation) and run the suite. Leave generated sqlc files and `docs/docs.go` untouched by hand.

### Undo a local example

Remove the route and import first. On a disposable database, check `migrate -path migrations -database "$TEST_DATABASE_URL" version`. If the generated migration is the latest applied version, use `migrate -path migrations -database "$TEST_DATABASE_URL" down 1` to drop the example table and its rows. In PowerShell use `$env:TEST_DATABASE_URL`. Restore your working tree from the pre-generation checkpoint, including generated SQL sources. For shared databases, keep published migrations and plan a new forward migration.

## Database

PostgreSQL integration uses [`pgx/v5`](https://github.com/jackc/pgx) (`pgxpool`), [`sqlc`](https://sqlc.dev/) (`v1.28.0`) for type-safe SQL code generation, and [`golang-migrate`](https://github.com/golang-migrate/migrate) (`v4.19.0`) compatible SQL migrations in `migrations/`.

New installations use two baseline migrations plus one for optional features. If you already have a database from an earlier template version, read [existing databases](#existing-databases) first.

### Enabling PostgreSQL

PostgreSQL is optional by default (`DATABASE_ENABLED=false`). When `DATABASE_ENABLED=true`:
- `DATABASE_URL` must be a valid `postgres://` or `postgresql://` connection URI.
- The server initializes a `pgxpool.Pool` at startup, verifies connectivity via a bounded ping (`DATABASE_CONNECT_TIMEOUT`), and closes the pool during graceful shutdown.
- `GET /api/health/ready` checks database connectivity and returns `503 Service Unavailable` if PostgreSQL is unreachable.

Follow the [local API setup](getting-started.md#local-api-with-postgresql) to set `.env` and apply migrations manually. Make reads `DATABASE_URL` from the command line or shell environment.

### Database Migrations

Versioned SQL migration pairs (`NNNNNN_name.up.sql` and `NNNNNN_name.down.sql`) live in `migrations/` and are embedded via `migrations/fs.go`.

| Version | Module | Contents |
| --- | --- | --- |
| [000001](../migrations/000001_create_users.up.sql) | Users | Profiles, verification timestamp, session generation, roles `admin` and `user` (default), and indexes |
| [000002](../migrations/000002_create_auth.up.sql) | Auth | Credentials, provider identities, sessions, actions, factors, OAuth flows and the user invalidation trigger |
| [000003](../migrations/000003_optional_features.up.sql) | [Optional features](features.md#optional-features) | File metadata, email jobs, admin request keys and audit events |

Apply all three on a new database with `make migrate-up`. This does not turn on authentication. An installation using only the users module can stop at version 1. Rolling back auth preserves users but permanently removes all six auth tables, the trigger and its function. Rolling back users drops the users table. Add future schema changes as new migrations starting at version 4. A current version 2 installation can run with all new flags off. Rolling back version 3 drops all four feature tables. Drain jobs and clean up stored objects before dropping their metadata.

#### Existing databases

The previous four-step history and this baseline reuse version numbers. Check which files originally created your database. Stop writers and take a tested backup before changing migration history. Keep migration runners separate. Do not use `down` to renumber an existing database.

- For a disposable environment, use a new empty database and apply all migrations.
- For a database managed by the CLI, check `migrate -path migrations -database "$DATABASE_URL" version`. Only for a clean legacy version 4, compare the schema to a fresh baseline through 000002 on the same PostgreSQL version, including constraints, indexes, functions and triggers. Use `pg_dump --schema-only --no-owner --no-privileges --exclude-table=public.schema_migrations` on each database (adjust the schema name if needed). After confirming equivalence, run `migrate -path migrations -database "$DATABASE_URL" force 2` and check the version again. This changes the version marker only. It does not apply SQL or correct schema differences.
- For the legacy embedded runner, the equivalent clean history contains four rows (1, 2, 3, 4). After the same checks, retain only rows 1 and 2 in `schema_migrations` within a maintenance transaction. Never use CLI force on this multi-row history.
- If an old installation is on version 1, 2 or 3, first finish the original migration chain using the original files and runner. An old version 2 is **not** the new version 2. Stop if the database is dirty, the history is unknown, or the schemas differ.

After aligning legacy history with 000002, apply 000003 normally.

#### CLI Migrations (`golang-migrate`)

For local development and deployment pipelines, use the `golang-migrate` CLI (`migrate`):

```bash
# Apply all pending migrations
make migrate-up DATABASE_URL="postgres://app:app_local_dev_password@localhost:5432/app?sslmode=disable"

# Roll back the single most recent migration
make migrate-down DATABASE_URL="postgres://app:app_local_dev_password@localhost:5432/app?sslmode=disable"
```

#### Programmatic Migrations (`internal/platform/postgres`)

`postgres.ApplyMigrations` and `postgres.RollbackMigration` read the embedded `migrations.FS` files and provide `golang-migrate`-compatible semantics for isolated test schemas and programmatic bootstrapping:
- Acquires a PostgreSQL session advisory lock (`pg_advisory_lock`) to serialize concurrent migration callers.
- Tracks applied migration versions in `schema_migrations (version BIGINT PRIMARY KEY, dirty BOOLEAN NOT NULL DEFAULT FALSE)`.
- Applies only unapplied versions in ascending numerical order, recording each version inside its migration transaction (`ApplyMigrations` is idempotent).
- `RollbackMigration` rolls back only the single highest applied version and removes its row from `schema_migrations` (returning `postgres.ErrNoMigrations` when none remain).

Never run `migrate-down`, `RollbackMigration`, or destructive test migrations against a production database.

### Regenerating sqlc Code

SQL queries are checked into `internal/platform/postgres/queries/` and configured via `sqlc.yaml` (using `emit_pointers_for_null_types: true` with `pgx/v5`). Generated Go code lives in `internal/platform/postgres/sqlc/`.

After adding schema migrations or `.sql` query files, regenerate the Go access layer using `sqlc` (`v1.28.0`) or the pinned Docker image `sqlc/sqlc:1.28.0`:

```bash
# Uses local sqlc binary if installed, or falls back to docker run sqlc/sqlc:1.28.0
make sqlc

# Or run the pinned container directly:
docker run --rm -v "${PWD}:/src" -w /src sqlc/sqlc:1.28.0 generate
```

See [testing](#testing) for isolated database tests and deterministic fixtures.

### Design Rules

- Keep SQL explicit and parameterized.
- Pass `context.Context` through all database operations.
- Use `postgres.WithTx` for multi-statement transactions.
- Never log `DATABASE_URL` or include raw connection strings in error messages.

## Testing

Use the standard library `testing` package.

```bash
go test ./...
go test -race ./...
go vet ./...
```

Add unit tests for configuration, middleware, services, and validation. Integration tests should use explicitly configured test services and must never target production resources.

### Prepare a disposable database

For a fresh local PostgreSQL instance with the default Compose account, run these commands in PowerShell. Create the database once. Use your own local connection settings if changed.

~~~powershell
docker compose --profile postgres up -d --wait postgres
docker compose --profile postgres exec postgres createdb -U app shop_test
$env:TEST_DATABASE_URL = 'postgres://app:app_local_dev_password@127.0.0.1:5432/shop_test?sslmode=disable'
migrate -path migrations -database $env:TEST_DATABASE_URL up
go run ./tools/seed --count 100
go test -count=1 ./...
~~~

On Linux use `export TEST_DATABASE_URL='...'`. The seed CLI reads the shell variable only and checks that the connected database matches the requested name ending in `_test`. It adds 1–100000 users with stable IDs, timestamps and emails, without credentials. Reruns preserve existing rows. Use this dataset for local API and load tests. Point a development API at this database only if you want it to see these rows.

`make test-integration` runs the complete suite with caching disabled and requires the variable. Integration tests create and remove their own schemas. They require `TEST_DATABASE_URL` and never fall back to `DATABASE_URL`. The [PostgreSQL suite](../internal/platform/postgres/integration_test.go) covers migration replay, single-step rollback, CRUD and transactions. Generate [projects](#creating-a-module) with `--migration` to include its ownership tests.

### Performance tests

See [benchmarking](operations.md#pagination-and-local-benchmarks) for the HTTP load scenarios, SQL plans and local results. These tests are opt-in. The regular suite includes pool exhaustion, cancellation and cursor compatibility tests when `TEST_DATABASE_URL` is set.

### PostgreSQL read benchmark

Set `TEST_DATABASE_URL` to a disposable PostgreSQL database with schema creation privileges. The benchmark loads 100 deterministic fixture users into an isolated schema and reads the first one through the Gin handler and PostgreSQL. Only the benchmark raises the request limit to prevent throttling. Use `make benchmark` or the command below. Without the variable, database tests and the benchmark skip.

~~~sh
go test ./internal/modules/users -run '^$' -bench '^BenchmarkGetUserByID$' -benchmem -benchtime=2s
~~~
