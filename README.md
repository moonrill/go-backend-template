# Go Backend Template

A lightweight, modular REST API starter built with Go and Gin.

## Goals

- Consistent handler/service/repository boundaries.
- PostgreSQL via `pgx/v5`, `sqlc`, and versioned SQL migrations.
- Optional PostgreSQL, Redis, and S3-compatible object storage.
- Structured logging, health checks, optional Prometheus metrics and tracing.
- Secure defaults, graceful shutdown, Docker-based development.
- Documentation and an example CRUD module.

## Requirements

- A supported Go release compatible with `go.mod`.
- Docker Engine and Docker Compose (optional, for local dependencies).

## Quick start

1. Copy `.env.example` to `.env` and review the values.
2. Download dependencies: `go mod tidy`
3. Run tests: `go test ./...`
4. Start the API: `go run ./cmd/api`

See [authentication and authorization](docs/authentication.md) before exposing business endpoints. Apply migration 000002 and configure AUTH_ENABLED and AUTH_JWT_SECRET to enable the auth module. The users API requires admin privileges with auth enabled. With auth disabled, users CRUD is restricted to development and test environments.

Available endpoints depend on configuration:
- `GET /api/health/live`
- `GET /api/health/ready` (evaluates PostgreSQL, Redis, and MinIO readiness when their respective flags are enabled)
- `GET /api/users`, `GET /api/users/:id`, `POST /api/users`, `PATCH /api/users/:id`, `DELETE /api/users/:id` (when `DATABASE_ENABLED=true`; see [`docs/openapi.yaml`](docs/openapi.yaml))
- `/api/auth/*` for registration, session management, own profile, and email actions when enabled
- `GET /api/swagger/index.html` (interactive Swagger UI API documentation, auto-redirected from `/api/swagger`)
- `GET /api/metrics` when metrics are enabled and operations access is allowed
- OpenTelemetry distributed tracing with OTLP exporter, W3C context propagation, trace-log correlation, and client instrumentation (PostgreSQL, Redis, MinIO)

## Configuration

See [Configuration](docs/configuration.md), [Database](docs/database.md), [Redis](docs/redis.md), [MinIO](docs/minio.md), and [Observability](docs/observability.md).

## Architecture

See [Architecture](docs/architecture.md).

## Security

See [Security](docs/security.md) for rate limits and operations access. Swagger and metrics are hidden in staging and production without a separate operations token.

## Development

```bash
make fmt
make test
make vet
make build
make swagger
make run
```

## License

MIT. Review and update `LICENSE` before distributing this template.
