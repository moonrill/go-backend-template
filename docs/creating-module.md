# Creating a module

Use a fresh checkout or [initialize a project](getting-started.md) first. From the root, preview the files and review the generated SQL before migrating.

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
- Apply migrations to a [test database](testing.md) and run `go test -count=1 ./...`. The example tests verify the foreign key, owner isolation and deletion. Inactive or soft-deleted owners do not appear in results. Hard deletion cascades to owned rows. Review that policy before deploying.

## Register the route explicitly

The generator leaves route registration and permissions to you. In `internal/server/wiring.go` import the path from `go.mod` followed by `/internal/modules/projects`. Inside `if cfg.Security.Enabled`, immediately after `a.RegisterRoutes(api)`, add

~~~go
projectService := projects.NewService(projects.NewRepository(dep.DB))
projects.NewHandler(projectService, auth.CurrentUserID).
    RegisterRoutes(api.Group("", a.Require))
~~~

Enable [authentication](authentication.md) and restart. `GET /api/projects` requires a session. Both roles see only their own rows. The owner comes from the session even if a caller sends `?owner_id=...`. For an admin-only route add `auth.Admin` after `a.Require`. Cross-owner access needs a separate explicit authorization rule and query.

Add Swagger annotations to the handler and update `docs/openapi.yaml` for the routes you choose to expose. [Regenerate Swagger](getting-started.md#regenerate-documentation) and run the suite. Leave generated sqlc files and `docs/docs.go` untouched by hand.

## Undo a local example

Remove the route and import first. On a disposable database, check `migrate -path migrations -database "$TEST_DATABASE_URL" version`. If the generated migration is the latest applied version, use `migrate -path migrations -database "$TEST_DATABASE_URL" down 1` to drop the example table and its rows. In PowerShell use `$env:TEST_DATABASE_URL`. Restore your working tree from the pre-generation checkpoint, including generated SQL sources. For shared databases, keep published migrations and plan a new forward migration.
