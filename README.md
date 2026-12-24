# Go Backend Template

A lightweight, modular REST API starter built with Go and Gin.

## Quick start

From the repository root with Go 1.26 or newer, run

~~~sh
go run ./cmd/api
~~~

Check [liveness](http://localhost:8080/api/health/live) or open [Swagger UI](http://localhost:8080/api/swagger/index.html). The default API starts without a local environment file, Docker or a database.

Starting your own project? [Preview a rename and choose a Compose setup](docs/getting-started.md) or [generate a module](docs/creating-module.md).

## Optional services

- Copy [.env.example](.env.example) to `.env` for local overrides. See [.env.full.example](.env.full.example) for additional settings.
- For users and [authentication](docs/authentication.md), enable PostgreSQL, follow the [migration guide](docs/database.md#database-migrations) through 000002, then set `AUTH_ENABLED=true` and a private `AUTH_JWT_SECRET`. With auth disabled, the example users routes are public in development and test only.
- For Docker, see [local Compose setups](docs/getting-started.md#local-compose-setups). Use `compose.yaml` for optional services and run migrations manually. Set `GRAFANA_ADMIN_PASSWORD` if you enable [monitoring](docs/observability.md).

## Endpoints

- `GET /api/health/live`
- `GET /api/health/ready` (evaluates PostgreSQL, Redis, and MinIO readiness when their respective flags are enabled)
- `GET /api/users`, `GET /api/users/:id`, `POST /api/users`, `PATCH /api/users/:id`, `DELETE /api/users/:id` (when `DATABASE_ENABLED=true`; see [`docs/openapi.yaml`](docs/openapi.yaml))
- `/api/auth/*` for registration, session management, own profile, and email actions when enabled
- `GET /api/swagger/index.html` (interactive Swagger UI API documentation, auto-redirected from `/api/swagger`)
- `GET /api/metrics` when metrics are enabled and operations access is allowed

For long lists, use `GET /api/users?include_total=false` or `GET /api/users?cursor=start`. See [pagination and benchmarks](docs/benchmarking.md).

## Configuration

See [Configuration](docs/configuration.md), [Database](docs/database.md), [Redis](docs/redis.md), [MinIO](docs/minio.md), and [Observability](docs/observability.md).

## Architecture

See [Architecture](docs/architecture.md).

## Security

See [Security](docs/security.md) for rate limits and operations access. Swagger and metrics are hidden in staging and production without a separate operations token.

## Development

Run `go test ./...` for the default suite. See [getting started](docs/getting-started.md) for integration tests and regenerating API documentation.

## License

MIT. Review and update `LICENSE` before distributing this template.
