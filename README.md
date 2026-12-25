# Go Backend Template

A lightweight, modular REST API starter built with Go and Gin.

## Quick start

From the repository root with Go 1.26 or newer, run

~~~sh
go run ./cmd/api
~~~

Check [liveness](http://localhost:8080/api/health/live) or open [Swagger UI](http://localhost:8080/api/swagger/index.html). The default API starts without a local environment file, Docker or a database.

Starting your own project? [Preview a rename and choose a Compose setup](docs/getting-started.md#getting-started) or [generate a module](docs/development.md#creating-a-module).

## Optional services

- Copy [.env.example](.env.example) to `.env` for local overrides. See [.env.full.example](.env.full.example) for additional settings.
- For users and [authentication](docs/features.md#authentication-and-authorization), enable PostgreSQL, follow the [migration guide](docs/development.md#database-migrations) through 000002, then set `AUTH_ENABLED=true` and a private `AUTH_JWT_SECRET`. With auth disabled, the example users routes are public in development and test only.
- [Optional features](docs/features.md#optional-features) include verification and reset emails, a PostgreSQL email worker, private image uploads, admin request idempotency and audit logs. All are off by default.
- For Docker, see [local Compose setups](docs/getting-started.md#local-compose-setups). Use `compose.yaml` for optional services and run migrations manually. Set `GRAFANA_ADMIN_PASSWORD` if you enable [monitoring](docs/operations.md#observability).

## Endpoints

- `GET /api/health/live`
- `GET /api/health/ready` (evaluates PostgreSQL, Redis, and MinIO readiness when their respective flags are enabled)
- `GET /api/users`, `GET /api/users/:id`, `POST /api/users`, `PATCH /api/users/:id`, `DELETE /api/users/:id` (when `DATABASE_ENABLED=true`; see [`docs/openapi.yaml`](docs/openapi.yaml))
- `/api/auth/*` for registration, session management, own profile, and email actions when enabled
- `GET /api/swagger/index.html` (interactive Swagger UI API documentation, auto-redirected from `/api/swagger`)
- `GET /api/metrics` when metrics are enabled and operations access is allowed

For long lists, use `GET /api/users?include_total=false` or `GET /api/users?cursor=start`. See [pagination and benchmarks](docs/operations.md#pagination-and-local-benchmarks).

## Documentation

| Guide | Topics |
| --- | --- |
| [Setup and configuration](docs/getting-started.md) | Project rename, local services, environment variables, Make commands and troubleshooting |
| [Development](docs/development.md) | Architecture, module generator, migrations, sqlc, Redis, MinIO and testing |
| [Features and security](docs/features.md) | Authentication, permissions, email, worker, file uploads, idempotency and audit logs |
| [Operations and performance](docs/operations.md) | Deployment, metrics, tracing, profiling, pagination and benchmarks |

Run `go test ./...` for the default suite. Swagger and metrics are hidden in staging and production without an independent operations token.

## License

MIT. Review and update `LICENSE` before distributing this template.
