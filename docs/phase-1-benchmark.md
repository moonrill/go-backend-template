# Phase 1 read benchmark

These measurements predate the move from the core subpackage to a flat users package.

Measured on 2026-12-18 with [BenchmarkGetUserByID](../internal/modules/users/integration_test.go). Each operation creates a request and recorder, invokes the real Gin handler and middleware, looks up a single seeded user through PostgreSQL, and compares the entire HTTP 200 body with the create response. Setup, migration, seed, and teardown are outside the timed loop.

The client uses httptest in process. PostgreSQL uses loopback TCP. Each sample reads the same row serially in its own test schema. These results measure average time per operation, including the test harness. They do not measure network HTTP throughput, tail latency, concurrent traffic, or a large dataset.

## Reproduction

- Windows amd64, Intel Core i7-10700, Go 1.27.3, GOMAXPROCS=8, PostgreSQL 17.4, shared_buffers=128MB, max_connections=50. The application pool has a minimum of 1 and maximum of 5 connections.
- Test configuration uses an access logger writing to io.Discard. Metrics, tracing export, Redis and MinIO are disabled.
- Baseline is commit c0ef8b2 with the same benchmark fixture. Candidate is the uncommitted Phase 1 working tree based on that commit. SHA-256 of its internal Go sources is 66753c96b5059d26f7a765167fa7d9f03a5fa88ae1ffb1e79cd50f56b15cc07f (sorted slash-separated paths relative to internal, each followed by LF and LF-normalized file contents, excluding test files).
- Set TEST_DATABASE_URL to a dedicated disposable PostgreSQL instance with schema creation privileges. Run the following command from the repository root. Without this variable the benchmark skips.

~~~sh
go test ./internal/modules/users -run '^$' -bench '^BenchmarkGetUserByID$' -benchtime=2s -count=5 -cpu=8
~~~

## Separate runs

| Version | Five samples in microseconds per operation | Median | Allocations/op |
| --- | --- | ---: | ---: |
| Baseline | 124.914, 120.023, 117.511, 120.578, 120.891 | 120.578 | 71 |
| Candidate | 130.448, 146.121, 267.357, 197.982, 157.936 | 157.936 | 71 |

These separate runs used freshly initialized instances with identical settings. The candidate median increased by 31% and its range was substantially wider. To check for time-dependent variation, the follow-up alternates both versions on the same instance.

## Paired runs

Extract c0ef8b2 into a separate directory. Copy the candidate's internal/modules/users/integration_test.go into that baseline so both binaries include the same benchmark. Build each using go test -c -o followed by the desired binary path and ./internal/modules/users. Set GOMAXPROCS=8. Run each binary with the following arguments, reversing the order on even rounds.

~~~sh
-test.run='^$' -test.bench='^BenchmarkGetUserByID$' -test.benchtime=2s
~~~

| Round | Baseline µs/op | Candidate µs/op |
| --- | ---: | ---: |
| 1 | 117.356 | 114.621 |
| 2 | 115.424 | 120.207 |
| 3 | 112.816 | 92.332 |
| 4 | 93.590 | 92.921 |
| 5 | 97.731 | 96.012 |
| 6 | 93.619 | 96.218 |
| Median | 105.274 | 96.115 |

Both versions allocated 71 times per operation (9,408–9,409 bytes). The median of the six within-round percentage changes was -1.24%. This compares adjacent samples to reduce the effect of both versions getting faster over time. The separate-run slowdown did not repeat consistently. These short samples do not establish a reliable speedup or slowdown.
