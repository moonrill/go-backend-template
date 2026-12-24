package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/postgres/sqlc"
)

func TestPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("skipping PostgreSQL integration test: TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Create an admin pool solely to create and drop the isolated test schema.
	adminPool, err := postgres.NewPool(ctx, config.DatabaseConfig{
		Enabled:        true,
		URL:            dsn,
		MaxConns:       2,
		MinConns:       0,
		ConnectTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("admin NewPool() error = %v", err)
	}
	t.Cleanup(adminPool.Close)

	// Isolate the test run inside a temporary schema so existing database objects are untouched.
	schemaName := fmt.Sprintf("test_phase2_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := adminPool.Exec(cleanupCtx, "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE"); err != nil {
			t.Error(err)
		}
	})

	// Configure a dedicated pool whose every connection uses search_path=<schemaName>.
	isolatedDSN, err := withSearchPath(dsn, schemaName)
	if err != nil {
		t.Fatalf("withSearchPath() error = %v", err)
	}

	pool, err := postgres.NewPool(ctx, config.DatabaseConfig{
		Enabled:           true,
		URL:               isolatedDSN,
		MaxConns:          5,
		MinConns:          1,
		ConnectTimeout:    3 * time.Second,
		MaxConnLifetime:   5 * time.Minute,
		MaxConnIdleTime:   1 * time.Minute,
		HealthCheckPeriod: 30 * time.Second,
	}, observability.QueryTracer{})
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}
	defer pool.Close()

	// Apply migrations and verify idempotency when called a second time.
	if err := postgres.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("first ApplyMigrations() error = %v", err)
	}
	if err := postgres.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("second ApplyMigrations() (idempotency) error = %v", err)
	}

	check := postgres.HealthCheck(pool, 2*time.Second)
	if err := check(ctx); err != nil {
		t.Fatalf("HealthCheck() error = %v", err)
	}

	testPoolRecovery(t, pool)
	queries := sqlc.New(pool)

	created, err := queries.CreateUser(ctx, sqlc.CreateUserParams{
		Email:    "alice@example.com",
		FullName: "Alice Example",
		Role:     "admin",
		IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if created.ID == "" || created.Email != "alice@example.com" || created.Role != "admin" {
		t.Fatalf("unexpected created user: %+v", created)
	}

	fetched, err := queries.GetUserByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetUserByID() error = %v", err)
	}
	if fetched.ID != created.ID || fetched.FullName != created.FullName {
		t.Fatalf("fetched = %+v, want %+v", fetched, created)
	}

	newName := "Alice Updated"
	newRole := "user"
	updated, err := queries.UpdateUser(ctx, sqlc.UpdateUserParams{
		ID:       created.ID,
		FullName: &newName,
		Role:     &newRole,
	})
	if err != nil {
		t.Fatalf("UpdateUser() error = %v", err)
	}
	if updated.FullName != newName || updated.Role != newRole {
		t.Fatalf("updated = %+v, want full_name=%q role=%q", updated, newName, newRole)
	}

	// Verify transaction rollback leaves data intact on error.
	_ = postgres.WithTx(ctx, pool, func(tx pgx.Tx) error {
		qtx := queries.WithTx(tx)
		if _, err := qtx.DeleteUser(ctx, created.ID); err != nil {
			return err
		}
		return fmt.Errorf("abort transaction")
	})

	if _, err := queries.GetUserByID(ctx, created.ID); err != nil {
		t.Fatalf("expected user to remain after rolled-back tx, got error: %v", err)
	}

	rows, err := queries.DeleteUser(ctx, created.ID)
	if err != nil {
		t.Fatalf("DeleteUser() error = %v", err)
	}
	if rows != 1 {
		t.Fatalf("DeleteUser() rows = %d, want 1", rows)
	}

	_, err = queries.GetUserByID(ctx, created.ID)
	if !postgres.IsNotFound(err) {
		t.Fatalf("expected IsNotFound after delete, got: %v", err)
	}

	testAtomicQueries(t, ctx, pool)
	// Rolling back auth must leave the users module intact.
	if _, err := pool.Exec(ctx, "UPDATE users SET email_verified_at=now() WHERE id=$1", created.ID); err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&applied); err != nil || applied < 2 {
		t.Fatalf("applied migrations: %d, %v", applied, err)
	}
	// Roll back generated modules before reaching auth (version 2).
	for range applied - 1 {
		if err := postgres.RollbackMigration(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	var authObjects int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_class WHERE relnamespace=current_schema()::regnamespace AND relname LIKE 'auth_%'").Scan(&authObjects); err != nil || authObjects != 0 {
		t.Fatalf("auth relations after rollback: %d, %v", authObjects, err)
	}
	var defaultRole string
	if err := pool.QueryRow(ctx, "INSERT INTO users(email,full_name) VALUES ('default@example.com','Default User') RETURNING role").Scan(&defaultRole); err != nil || defaultRole != "user" {
		t.Fatal("unexpected default role", defaultRole, err)
	}
	for _, legacy := range []string{"viewer", "member"} {
		if _, err := pool.Exec(ctx, "UPDATE users SET role=$1 WHERE email='default@example.com'", legacy); err == nil {
			t.Fatal("accepted legacy role", legacy)
		}
	}
	if err := postgres.ApplyMigrations(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var retained bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND email_verified_at IS NOT NULL)", created.ID).Scan(&retained); err != nil || !retained {
		t.Fatalf("upgrade lost user: %v", err)
	}
	for range applied {
		if err := postgres.RollbackMigration(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	if err := postgres.RollbackMigration(ctx, pool); !errors.Is(err, postgres.ErrNoMigrations) {
		t.Fatalf("extra RollbackMigration() error = %v, want ErrNoMigrations", err)
	}

	// Re-apply migrations after rollback to verify full up -> down -> up cycle.
	if err := postgres.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("re-ApplyMigrations() after rollback error = %v", err)
	}
}

func withSearchPath(dsn, searchPath string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("search_path", searchPath)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func testAtomicQueries(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	// Force a constraint failure at COMMIT, after both inserts succeeded.
	if _, err := pool.Exec(ctx, "ALTER TABLE users ADD UNIQUE (full_name) DEFERRABLE INITIALLY DEFERRED"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		want int
	}{
		{"commit", 2}, {"second insert fails", 0}, {"commit fails", 0}, {"cancel", 0}, {"abort", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			op, cancel := context.WithCancel(ctx)
			defer cancel()
			abort := errors.New("abort")
			var writes int
			err := postgres.WithQueries(op, pool, func(got context.Context, q *sqlc.Queries) error {
				if got != op {
					t.Fatal("lost caller context")
				}
				input := sqlc.CreateUserParams{Email: "first@example.test", FullName: "First", Role: "user", IsActive: true}
				if _, err := q.CreateUser(got, input); err != nil {
					return err
				}
				writes++
				if test.name == "cancel" {
					cancel()
					return nil
				}
				if test.name == "abort" {
					return abort
				}
				if test.name != "second insert fails" {
					input.Email = "second@example.test"
				}
				if test.name != "commit fails" {
					input.FullName = "Second"
				}
				if _, err := q.CreateUser(got, input); err != nil {
					return err
				}
				writes++
				return nil
			})
			switch test.name {
			case "commit":
				if err != nil {
					t.Fatal(err)
				}
			case "second insert fails":
				if writes != 1 || !postgres.IsUniqueViolation(err) {
					t.Fatalf("second insert: %v", err)
				}
			case "commit fails":
				if writes != 2 || err == nil || !strings.Contains(err.Error(), "commit transaction") {
					t.Fatalf("commit: %v", err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel: %v", err)
				}
			case "abort":
				if !errors.Is(err, abort) {
					t.Fatalf("abort: %v", err)
				}
			}
			if n := pool.Stat().AcquiredConns(); n != 0 {
				t.Fatalf("leaked %d connections", n)
			}
			var count int
			if err := pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE email LIKE '%@example.test'").Scan(&count); err != nil || count != test.want {
				t.Fatalf("rows=%d want=%d err=%v", count, test.want, err)
			}
			if _, err := pool.Exec(ctx, "DELETE FROM users WHERE email LIKE '%@example.test'"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func testPoolRecovery(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range pool.Config().MaxConns {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Release()
	}
	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if err := pool.Ping(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("pool wait: %v", err)
	}
}

func TestSlowQueryRecovery(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pool, err := postgres.NewPool(ctx, config.DatabaseConfig{Enabled: true, URL: dsn, MaxConns: 1}, observability.QueryTracer{})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	slow, stop := context.WithTimeout(ctx, 300*time.Millisecond)
	defer stop()
	if _, err := pool.Exec(slow, "SELECT pg_sleep(2)"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow query: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	observability.MetricsHandler(pool).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "postgres_pool_wait_seconds_total") || !strings.Contains(w.Body.String(), "postgres_query_duration_seconds_count") || strings.Contains(w.Body.String(), "pg_sleep") {
		t.Fatal("missing or unbounded database metrics")
	}
}
