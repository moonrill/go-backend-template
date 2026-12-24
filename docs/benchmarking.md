# Pagination and local benchmarks

## Choosing a list request

| GET /api/users | Response metadata |
| --- | --- |
| `?page=1&page_size=20` | Existing default with page, page_size, total_items and total_pages, including zero totals |
| `?page=1&page_size=20&include_total=false` | page and page_size only. Skips COUNT and still supports filtering, sorting and search |
| `?cursor=start&page_size=20` | page_size and an opaque next_cursor when more rows exist |

Pass the returned value as `cursor` for the next request. Stop when `next_cursor` is absent. Cursor mode uses created_at descending and ID ascending, fetches one extra row, and skips COUNT. Combining it with page, explicit totals, nondefault ordering or filters returns 400. The cursor represents a position, grants no access and does not require the previous row to exist. Newer rows may appear on a fresh traversal. The list reflects live data.

## Reproduce

Use a disposable [test database](testing.md) with schema creation privileges. The harness creates random schemas and inserts 100,000 users with deterministic IDs and timestamps. It drops each write schema after the scenario. No external API is targeted. Run from the repository root.

~~~sh
go test -v -count=3 -timeout=30m ./tests/benchmark -run '^TestLoad$' -load=1s -clients=1
go test -v -count=3 -timeout=30m ./tests/benchmark -run '^TestLoad$' -load=1s -clients=32
go test -v -count=3 ./tests/benchmark -run '^TestLoad$/(list20|noTotal|deep|cursor)$' -load=1500ms -clients=32
go test -v ./tests/benchmark -run '^TestLoad$/noTotal$' -load=60s -clients=32
~~~

For plans, use Bash, GNU sed and psql on a fresh PostgreSQL 17 test database with pg_trgm available. Inspect the target first. The script runs DDL and writes in a transaction that rolls back. It extracts SQL from the checked-in sqlc output. Save the script and SQL inputs with LF line endings.

~~~sh
set -o pipefail
bash tests/benchmark/plans.sh | psql -X "$TEST_DATABASE_URL" > plans.txt
~~~

## Local measurements

Docker Desktop Linux amd64, Intel i7-10700, 16 logical CPUs, Go 1.26.12, PostgreSQL 17.4 in another container, pool max 16. The HTTP client and Gin server shared a process over loopback. Real middleware, HTTP metrics on, tracing off, logs discarded, no Redis or response cache. The fixture pool uses pgx directly without the application tracer. The rate limit was raised in tests only. Warm-up was one sequential readiness call per client. Response validation, JSON parsing and client allocations are included.

At 32 clients the median throughput for the first 20 rows was **733 RPS with totals** and **13,583 without**. At position 90,000, numbered pages with totals returned **151 RPS** and cursors **13,818**. Those comparisons change metadata. The default API still computes the exact count. The separate plans below isolate the offset cost.

The 60-second noTotal run completed 730,364 valid requests with zero failures. A short ramp from 64 to 128 clients increased throughput by about 6% while p95 rose from 8.23 to 12.90 ms. Repeat on dedicated hardware before sizing a deployment.

<details>
<summary>Results by scenario and measurement cost</summary>

Base means commit `48be6ed` with the load harness added. Each base cell uses three one-second rounds. A failed search assertion initially expected 20 rows. The 19 matching fixtures were verified and that scenario rerun. Current means the Phase 5 working tree. The paired list, search and Swagger runs used three 1.5-second rounds at 1 and 32 clients, sharing a read-only dataset within a round. Other client counts used one 2-second ramp each. Soak used one minute. No invalid responses were included in the reported runs.

Read uses one fixed ID. Auth measures `GET /api/auth/me` after registration and login. Other scenarios use development routes with auth off. Mixed performs four reads per update. Delete is soft deletion. Write counts are checked against PostgreSQL. Search uses `9999`, deep reads page 4501, cursor starts at the equivalent boundary, and swagger downloads doc.json.

Values are per-column medians. Range is min-max RPS. CPU is Go process CPU seconds per wall second. Heap and goroutines are end samples. GC counts collections during the round. Wait sums time across successful empty-pool acquisitions. Short rounds, shared host load, overlapping runs and small search samples make these directional. The base Swagger run exposed a concurrent rendering race. The updated handler caches an immutable document.

| Run | Clients | Route | Valid RPS | Range | p50/p95/p99 ms | CPU cores | Heap MiB | B/op | Allocs/op | GC | Goroutines | Wait ms |
|---|---:|---|---:|---|---|---:|---:|---:|---:|---:|---:|---:|
| base | 1 | auth | 1360 | 1007-1522 | 0.68/0.91/1.99 | 0.84 | 10.5 | 19196 | 256 | 2 | 8 | 0 |
| base | 1 | create | 407 | 363-555 | 1.84/4.38/7.4 | 0.3 | 16.6 | 16380 | 203 | 0 | 8 | 0 |
| base | 1 | deep | 5 | 5-11 | 132.91/443.52/443.52 | 0.02 | 11 | 99006 | 645 | 0 | 8 | 0 |
| base | 1 | delete | 527 | 190-546 | 1.82/2.21/2.62 | 0.25 | 16.2 | 12032 | 149 | 0 | 8 | 0 |
| base | 1 | health | 7074 | 3534-7119 | 0.14/0.22/0.29 | 1.38 | 18.4 | 10631 | 131 | 7 | 8 | 0 |
| base | 1 | list100 | 33 | 26-102 | 29.99/38.29/40.75 | 0.09 | 16.1 | 230668 | 1054 | 0 | 8 | 0 |
| base | 1 | list20 | 92 | 84-98 | 10.48/14.09/20.82 | 0.11 | 15.5 | 60551 | 377 | 0 | 8 | 0 |
| base | 1 | mixed | 937 | 918-1274 | 0.57/3.43/6.55 | 0.59 | 13.8 | 13933 | 173 | 1 | 8 | 0 |
| base | 1 | read | 2100 | 1972-2419 | 0.46/0.58/0.68 | 1.05 | 17 | 13240 | 166 | 2 | 8 | 0 |
| base | 1 | search | 4 | 3-4 | 249.82/276.17/276.17 | 0.01 | 10.5 | 126658 | 684 | 0 | 8 | 0 |
| base | 1 | swagger | 690 | 374-694 | 1.28/3.06/6.04 | 1.16 | 13.2 | 597290 | 261 | 41 | 8 | 0 |
| base | 1 | update | 451 | 151-544 | 2.07/2.84/4.06 | 0.34 | 16.9 | 16219 | 194 | 0 | 8 | 0 |
| base | 32 | auth | 5134 | 3420-17060 | 2.85/19.18/47.03 | 4.13 | 22.7 | 19646 | 262 | 8 | 101 | 11191.32 |
| base | 32 | create | 6006 | 5621-6078 | 5.01/6.47/19.45 | 2.59 | 23.5 | 16207 | 204 | 8 | 101 | 14522.05 |
| base | 32 | deep | 62 | 59-62 | 229.78/1108.03/1189.01 | 0.13 | 16.3 | 82898 | 449 | 1 | 101 | 20257.52 |
| base | 32 | delete | 3772 | 595-5151 | 5.77/25.3/41.16 | 1.72 | 16.2 | 12232 | 152 | 4 | 101 | 15074.61 |
| base | 32 | health | 72611 | 50000-75097 | 0.28/1.48/3.28 | 11.74 | 19.4 | 10512 | 130 | 71 | 101 | 0 |
| base | 32 | list100 | 658 | 525-676 | 46.01/67.36/76.97 | 1.15 | 20.6 | 241617 | 1031 | 15 | 101 | 15718.26 |
| base | 32 | list20 | 676 | 473-707 | 46.78/65.37/78.38 | 0.7 | 24.2 | 62805 | 378 | 3 | 101 | 16013.58 |
| base | 32 | mixed | 7030 | 3276-17265 | 2.18/14.98/40.27 | 3.45 | 22.5 | 14017 | 175 | 8 | 101 | 13832.93 |
| base | 32 | read | 27829 | 27404-29915 | 0.91/2.47/4.23 | 7.84 | 21.5 | 13221 | 168 | 30 | 101 | 8613.6 |
| base | 32 | search | 30 | 23-32 | 874.83/1146.93/1183.64 | 0.09 | 16.6 | 106582 | 532 | 0 | 101 | 20110.66 |
| base | 32 | swagger | 2517 | 1308-5372 | 8.66/31.08/93.65 | 6.74 | 23.4 | 611399 | 265 | 107 | 101 | 0 |
| base | 32 | update | 4180 | 2913-5737 | 6.86/12.15/27.84 | 2.31 | 14.5 | 16158 | 197 | 6 | 101 | 14883.74 |
| current | 1 | cursor | 1523 | 1505-1559 | 0.64/0.8/0.98 | 0.9 | 18.6 | 59504 | 366 | 13 | 8 | 0 |
| current | 1 | deep | 21 | 21-22 | 45.39/57.43/66.55 | 0.03 | 12.5 | 68196 | 403 | 0 | 8 | 0 |
| current | 1 | list100 | 89 | 81-97 | 10.96/13.4/15.16 | 0.13 | 14.5 | 229614 | 1018 | 3 | 8 | 0 |
| current | 1 | list20 | 93 | 91-96 | 10.65/12.15/18.2 | 0.11 | 18 | 60342 | 369 | 0 | 8 | 0 |
| current | 1 | noTotal | 1496 | 1429-1529 | 0.64/0.83/1.04 | 0.86 | 15.7 | 57948 | 351 | 13 | 8 | 0 |
| current | 1 | search | 5 | 5-5 | 202.84/224.76/224.76 | 0.01 | 11 | 91980 | 520 | 0 | 8 | 0 |
| current | 1 | swagger | 1658 | 1631-1700 | 0.56/0.79/1.45 | 1.34 | 17.9 | 241027 | 144 | 60 | 9 | 0 |
| current | 8 | noTotal | 5643 | 5643-5643 | 1.13/2.71/5.7 | 3.55 | 19.9 | 58203 | 351 | 65 | 29 | 82.54 |
| current | 16 | noTotal | 10353 | 10353-10353 | 1.29/2.98/4.52 | 5.64 | 15.8 | 58027 | 351 | 105 | 53 | 218.97 |
| current | 32 | cursor | 13818 | 12267-13929 | 1.93/5.01/6.74 | 7.25 | 26.2 | 59399 | 368 | 92 | 101 | 12900.14 |
| current | 32 | deep | 151 | 147-159 | 203.6/241.42/262.58 | 0.24 | 20.9 | 63236 | 384 | 1 | 101 | 24615.71 |
| current | 32 | list100 | 711 | 696-721 | 44.22/57.5/64.08 | 1.15 | 17.3 | 237302 | 1021 | 23 | 101 | 22946.34 |
| current | 32 | list20 | 733 | 710-747 | 42.63/59.69/78.55 | 0.69 | 18.5 | 62057 | 375 | 6 | 101 | 23841.15 |
| current | 32 | noTotal | 13583 | 13409-14316 | 1.97/4.99/6.42 | 6.99 | 17.6 | 57881 | 353 | 89 | 101 | 13027.35 |
| current | 32 | search | 34 | 32-35 | 906.9/963.91/976.26 | 0.05 | 17.9 | 73205 | 417 | 0 | 101 | 26272.21 |
| current | 32 | swagger | 9285 | 8923-9620 | 2.7/9.26/13.39 | 11.24 | 23.9 | 239373 | 144 | 214 | 102 | 0 |
| current | 64 | noTotal | 12023 | 12023-12023 | 4.66/8.23/12.05 | 6.28 | 23 | 58046 | 353 | 101 | 197 | 81358.6 |
| current | 128 | noTotal | 12700 | 12700-12700 | 9.32/12.9/25.47 | 6.51 | 29.6 | 57930 | 353 | 90 | 389 | 202950.7 |
| soak | 32 | noTotal | 12172 | 12172-12172 | 2.24/5.46/7.46 | 6.22 | 22.8 | 57789 | 353 | 2701 | 101 | 540405.5 |

</details>

## SQL costs

Single custom plans from `EXPLAIN (ANALYZE, BUFFERS)`. One seeded row was changed to admin. Entries show execution time in ms and shared buffer hits. The empty list query is measured independently although the default API short-circuits after an empty count.

| Case | Count ms / hits | List ms / hits |
| --- | --- | --- |
| First page | 14.769 / 1639 | 0.089 / 5 |
| Offset 90,000 | 14.885 / 1639 | 43.337 / 1920 |
| Cursor after 90,000 | skipped | 0.071 / 4 |
| Admin only | 0.054 / 3 | 0.064 / 3 |
| No match | 113.861 / 1639 | 112.688 / 1639 |
| Substring 9999 | 106.368 / 1639 | 107.515 / 2132 |
| Same substring with two trigram indexes | 0.817 / 108 | 173.578 / 4140 |

The two GIN indexes added 7,264 KiB. For 1,000 rows, insert went from 9.555 to 36.539 ms and update from 20.748 to 57.110 ms. The list planner sometimes preferred the timestamp index and filtered 99,981 rows. An earlier trial with the trigram plan took 0.719 ms. Keep the original indexes until representative searches justify the extra writes. No schema migration is required.

<details>
<summary>Saved execution plans for the deep page and cursor</summary>

~~~text
Aggregate  (cost=2889.00..2889.01 rows=1 width=8) (actual time=14.866..14.867 rows=1 loops=1)
   Buffers: shared hit=1639
   ->  Seq Scan on users  (cost=0.00..2639.00 rows=100000 width=0) (actual time=0.009..10.418 rows=100000 loops=1)
         Filter: (deleted_at IS NULL)
         Buffers: shared hit=1639
 Planning Time: 0.072 ms
 Execution Time: 14.885 ms
(7 rows)

 Limit  (cost=8658.39..8660.32 rows=20 width=250) (actual time=43.276..43.282 rows=20 loops=1)
   Buffers: shared hit=1920
   ->  Incremental Sort  (cost=0.48..9620.38 rows=100000 width=250) (actual time=0.048..40.706 rows=90020 loops=1)
         Sort Key: created_at DESC, id
         Presorted Key: created_at
         Full-sort Groups: 2814  Sort Method: quicksort  Average Memory: 29kB  Peak Memory: 29kB
         Buffers: shared hit=1920
         ->  Index Scan using idx_users_created_at on users  (cost=0.42..5120.38 rows=100000 width=250) (actual time=0.021..17.107 rows=90021 loops=1)
               Buffers: shared hit=1920
 Planning Time: 0.138 ms
 Execution Time: 43.337 ms
(11 rows)

PREPARE

 Limit  (cost=0.49..2.81 rows=21 width=106) (actual time=0.035..0.038 rows=21 loops=1)
   Buffers: shared hit=4
   ->  Incremental Sort  (cost=0.49..1011.67 rows=9159 width=106) (actual time=0.035..0.036 rows=21 loops=1)
         Sort Key: created_at DESC, id
         Presorted Key: created_at
         Full-sort Groups: 1  Sort Method: quicksort  Average Memory: 27kB  Peak Memory: 27kB
         Buffers: shared hit=4
         ->  Index Scan using idx_users_created_at on users  (cost=0.42..599.51 rows=9159 width=106) (actual time=0.018..0.022 rows=22 loops=1)
               Index Cond: (created_at <= '2025-01-01 02:46:41+00'::timestamp with time zone)
               Filter: ((created_at < '2025-01-01 02:46:41+00'::timestamp with time zone) OR (id > '00000000-0000-4000-8000-000000010001'::uuid))
               Rows Removed by Filter: 1
               Buffers: shared hit=4
 Planning:
   Buffers: shared hit=17
 Planning Time: 0.296 ms
 Execution Time: 0.071 ms
(16 rows)
~~~

</details>

## Regression policy

For a local review, investigate a repeated drop of over 20% in median throughput or a rise of over 25% in median p95 for the same list mode and client count. Across the 32-client paired list runs the widest RPS range was about 14% of the minimum. Compare at least three interleaved rounds with matching telemetry and data. Rerun noisy samples, verify every response and treat incorrect results as failures. Do not enforce thresholds on other routes or automate a CI gate from these local samples. Dedicated saturation testing and PR automation remain deferred.
