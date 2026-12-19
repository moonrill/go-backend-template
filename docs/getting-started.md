# Getting started

Run `go run ./cmd/api` from the repository root with Go 1.26 or newer. Go downloads required modules on first use. Visit [the health endpoint](http://localhost:8080/api/health/live) to verify the server.

## Customize a fresh checkout

Run from the repository root. Review the preview, then drop `--dry-run`.

~~~sh
go run ./tools/init --name shop --module example.org/team/shop --dry-run
go run ./tools/init --name shop --module example.org/team/shop
~~~

Use a lowercase slug and a valid Go module path. This updates imports, module metadata, application defaults and documentation. It creates a local `.env` from non-secret example settings only when missing. Repeating the same command preserves your changes. Use a fresh checkout for a different project.

## Enable features as needed

- [Configuration](configuration.md) describes optional overrides. Copy [the short example](../.env.example) to `.env` only if you need local settings.
- Follow [database setup](database.md) before enabling [authentication](authentication.md).
- Run `go test ./...` for the default suite. See [testing](testing.md) for database tests and benchmarks.

## Local Compose setups

Use [compose.yaml](../compose.yaml) with Docker Compose v2.24+. Profiles start containers. Enable each connection separately in `.env` and run migrations manually.

### API only

With the default settings, run `make dev` for hot reload or `docker compose up -d --build api` for a containerized API. Choose one to avoid a port conflict. Both health endpoints return 200 and `/api/users` returns 404 without PostgreSQL.

### Local API with PostgreSQL

Start PostgreSQL alone and wait for it to accept connections.

~~~sh
docker compose --profile postgres up -d --wait postgres
~~~

For the default local database, set these values in `.env`. If the file is missing, copy `.env.example` first.

~~~dotenv
DATABASE_ENABLED=true
DATABASE_URL=postgres://app:app_local_dev_password@127.0.0.1:5432/app?sslmode=disable
~~~

Install the `migrate` CLI and check [existing databases](database.md#existing-databases) before reusing a volume. Make reads `DATABASE_URL` from the shell or command line, so pass the same URL when migrating a new database.

~~~sh
make migrate-up DATABASE_URL="postgres://app:app_local_dev_password@127.0.0.1:5432/app?sslmode=disable"
make dev
~~~

After setup, repeat the migration step only when there are pending migrations. In development, `GET /api/users` now returns 200 with auth disabled. [Authentication](authentication.md) is optional and restricts these routes to admins.

### Optional services

Start only the services you need. For a local API, use these settings with the default ports and development credentials.

| Service | Command | Settings in `.env` |
| --- | --- | --- |
| [Redis](redis.md) | `docker compose --profile redis up -d --wait redis` | `REDIS_ENABLED=true` and `REDIS_URL=redis://127.0.0.1:6379/0` |
| [MinIO](minio.md) | `docker compose --profile minio up -d --wait minio` | `MINIO_ENABLED=true`, `MINIO_ENDPOINT=127.0.0.1:9000`, `MINIO_ACCESS_KEY=minioadmin` and `MINIO_SECRET_KEY=minioadmin` |

To start all three dependencies together, run `docker compose --profile postgres --profile redis --profile minio up -d --wait postgres redis minio`. Restart the API after editing `.env`. If you run the API in Docker, use `postgres:5432`, `redis:6379` and `minio:9000` in its connection settings. Keep the host address for migrations run from your terminal.

For [monitoring](observability.md), set `GRAFANA_ADMIN_PASSWORD` and review the Alloy Docker socket mount first. Run `docker compose --profile monitoring up -d prometheus grafana tempo loki alloy` to leave k6 idle.

Check `/api/health/live` and `/api/health/ready`. When an enabled dependency is unavailable, readiness should return 503 while liveness stays 200. Use `docker compose --profile "*" down` to stop the Compose project and retain named volumes.

## Development commands

The right column works in PowerShell without Make. On the first run, `make dev` downloads and caches Air through Go. It needs internet access but no global Air installation. Install sqlc, Swag or migrate only for commands that use them. See [testing](testing.md) before seeding or running database tests.

| Make | Direct |
| --- | --- |
| `make init name=shop module=example.org/team/shop args=--dry-run` | `go run ./tools/init --name shop --module example.org/team/shop --dry-run` |
| `make generate module=projects args="--migration --query"` | `go run ./tools/generator --module projects --migration --query` |
| `make seed args="--count 100"` | `go run ./tools/seed --count 100` |
| `make dev` | `go run github.com/air-verse/air@v1.63.0 -c .air.toml` |
| `make lint` | `go vet ./...` then `gofmt -l .` (expect no paths) |
| `make test-integration` | `go test -count=1 ./...` with `TEST_DATABASE_URL` set |
| `make benchmark` | `go test ./internal/modules/users -run '^$' -bench BenchmarkGetUserByID -benchmem` |

Follow [creating a module](creating-module.md) to add the projects example and choose permissions.

## Startup troubleshooting

- Check `docker compose ps -a` and `docker compose logs api`. For a migration error, check the CLI output and [database version](database.md#existing-databases) before retrying.
- Port busy? Set `API_HOST_PORT` for Compose or `APP_PORT` for local Go. Host processes use published ports on localhost. Containers use service DNS names and internal ports.
- If a pull fails, set `MINIO_IMAGE` to a trusted compatible image containing curl. Verify its credentials and bucket settings. A local test used `pgsty/minio:RELEASE.2026-08-04T00-00-00Z`.
- For 503, check enabled services and credentials. For missing routes, check feature flags, migrations and route registration. Recreate the API after changing environment variables.

## Regenerate documentation

The generated `docs/docs.go` and sqlc sources are included. You only need the generators when changing annotations or queries.

- After API changes, run `make swagger` or `swag init -g cmd/api/main.go -o docs --outputTypes go`, update `docs/openapi.yaml` and run `go test ./docs`.
- To export standalone Swagger files, run `swag init -g cmd/api/main.go -o docs --outputTypes json,yaml`. These exports are ignored by Git. The running API serves its specification at `/api/swagger/doc.json`.
- After SQL changes, run `make sqlc` or `sqlc generate`.
