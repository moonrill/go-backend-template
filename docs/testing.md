# Testing

Use the standard library `testing` package.

```bash
go test ./...
go test -race ./...
go vet ./...
```

Add unit tests for configuration, middleware, services, and validation. Integration tests should use explicitly configured test services and must never target production resources.

## PostgreSQL read benchmark

Set `TEST_DATABASE_URL` to a disposable PostgreSQL database with schema creation privileges. The benchmark reads a seeded user through the Gin handler and PostgreSQL. Without the variable, database tests and the benchmark skip.

~~~sh
go test ./internal/modules/users -run '^$' -bench '^BenchmarkGetUserByID$' -benchmem -benchtime=2s
~~~
