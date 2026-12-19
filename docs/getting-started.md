# Getting started

Run `go run ./cmd/api` from the repository root with Go 1.26 or newer. Go downloads required modules on first use. Visit [the health endpoint](http://localhost:8080/api/health/live) to verify the server.

## Enable features as needed

- [Configuration](configuration.md) describes optional overrides. Copy [the short example](../.env.example) to `.env` only if you need local settings.
- Follow [database setup](database.md) before enabling [authentication](authentication.md).
- Run `go test ./...` for the default suite. See [testing](testing.md) for database tests and benchmarks.

## Regenerate documentation

The generated `docs/docs.go` and sqlc sources are included. You only need the generators when changing annotations or queries.

- After API changes, run `make swagger` with the Swag CLI installed, update `docs/openapi.yaml` and run `go test ./docs`.
- To export standalone Swagger files, run `swag init -g cmd/api/main.go -o docs --outputTypes json,yaml`. These exports are ignored by Git. The running API serves its specification at `/api/swagger/doc.json`.
- After SQL changes, run `make sqlc`.
