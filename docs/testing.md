# Testing

Use the standard library `testing` package.

```bash
go test ./...
go test -race ./...
go vet ./...
```

Add unit tests for configuration, middleware, services, and validation. Integration tests should use explicitly configured test services and must never target production resources.

## Prepare a disposable database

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

`make test-integration` runs the complete suite with caching disabled and requires the variable. Integration tests create their own schemas. Generate [projects](creating-module.md) with `--migration` to include its ownership tests.

## Performance tests

See [benchmarking](benchmarking.md) for the HTTP load scenarios, SQL plans and local results. These tests are opt-in. The regular suite includes pool exhaustion, cancellation and cursor compatibility tests when `TEST_DATABASE_URL` is set.

## PostgreSQL read benchmark

Set `TEST_DATABASE_URL` to a disposable PostgreSQL database with schema creation privileges. The benchmark loads 100 deterministic fixture users into an isolated schema and reads the first one through the Gin handler and PostgreSQL. Only the benchmark raises the request limit to prevent throttling. Use `make benchmark` or the command below. Without the variable, database tests and the benchmark skip.

~~~sh
go test ./internal/modules/users -run '^$' -bench '^BenchmarkGetUserByID$' -benchmem -benchtime=2s
~~~
