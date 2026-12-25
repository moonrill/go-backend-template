#!/usr/bin/env bash
# Emit a psql script for a disposable PostgreSQL database. All DDL rolls back.
set -euo pipefail
cd "$(dirname "$0")/../.."
query() {
  sed -n "/^const $1 = /,/^\x60$/{ /^const /d; /^\x60$/d; p; }" internal/platform/postgres/sqlc/${2:-users}.sql.go
  echo ';'
}
cat <<'SQL'
\set ON_ERROR_STOP on
BEGIN;
CREATE SCHEMA perf_probe;
SET LOCAL search_path = perf_probe, public;
SQL
cat migrations/000001_create_users.up.sql
sed 's/\$1::integer/100000/g' tests/fixtures/users.sql
if [[ "${1:-}" == login ]]; then
  cat migrations/000002_create_auth.up.sql
  cat <<'SQL'
INSERT INTO auth_credentials(user_id,password_hash) SELECT id,'fixture' FROM users;
ANALYZE users;
ANALYZE auth_credentials;
PREPARE login_probe AS
SQL
  query loginAccount auth
  echo "EXPLAIN (ANALYZE, BUFFERS) EXECUTE login_probe('fixture-50000@example.test');"
  echo 'ROLLBACK;'
  exit 0
fi
cat <<'SQL'
CREATE EXTENSION IF NOT EXISTS pg_trgm;
UPDATE users SET role='admin' WHERE email='fixture-1@example.test';
ANALYZE users;
SET LOCAL plan_cache_mode = force_custom_plan;
PREPARE count_probe AS
SQL
query countUsers
echo 'PREPARE list_probe AS'
query listUsers
probe() {
  echo "\echo $1"
  echo "EXPLAIN (ANALYZE, BUFFERS) EXECUTE count_probe($2);"
  echo "EXPLAIN (ANALYZE, BUFFERS) EXECUTE list_probe($2,'created_at','desc',$3,20);"
}
writes() {
  cat <<'SQL'
SAVEPOINT writes;
EXPLAIN (ANALYZE, BUFFERS) INSERT INTO users(email,full_name)
SELECT 'write-'||i||'@example.test','Write Test' FROM generate_series(1,1000) i;
EXPLAIN (ANALYZE, BUFFERS) UPDATE users SET full_name='Changed' WHERE created_at < '2025-01-01 00:16:41+00';
ROLLBACK TO writes;
SQL
}
probe first NULL,NULL,NULL 0
probe deep NULL,NULL,NULL 90000
echo 'PREPARE seek_probe AS'
query listUsersAfter
echo "EXPLAIN (ANALYZE, BUFFERS) EXECUTE seek_probe('2025-01-01 02:46:41+00','00000000-0000-4000-8000-000000010001',21);"
probe selective "'admin',NULL,NULL" 0
probe empty "NULL,NULL,'absent'" 0
probe substring "NULL,NULL,'9999'" 0
writes
cat <<'SQL'
CREATE INDEX perf_email ON users USING gin (email gin_trgm_ops) WHERE deleted_at IS NULL;
CREATE INDEX perf_name ON users USING gin (full_name gin_trgm_ops) WHERE deleted_at IS NULL;
SELECT pg_size_pretty(pg_relation_size('perf_email')+pg_relation_size('perf_name')) AS extra_space;
SQL
probe trigram "NULL,NULL,'9999'" 0
writes
echo 'ROLLBACK;'
