// Command seed adds reproducible, credential-free data to a migrated test database.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moonrill/go-backend-template/tests/fixtures"
)

func main() {
	count := flag.Int("count", 100, "number of fixture users (1..100000)")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	n, err := seed(ctx, os.Getenv("TEST_DATABASE_URL"), *count)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Added %d fixture users. Existing records were preserved.\n", n)
}

func seed(ctx context.Context, dsn string, count int) (int64, error) {
	if count < 1 || count > 100000 {
		return 0, errors.New("count must be between 1 and 100000")
	}
	if dsn == "" {
		return 0, errors.New("set TEST_DATABASE_URL explicitly")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || !strings.HasSuffix(cfg.Database, "_test") {
		return 0, errors.New("TEST_DATABASE_URL must target a database ending in _test")
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return 0, errors.New("test database connection failed")
	}
	defer conn.Close(context.Background())
	var n int64
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		var actual string
		if e := tx.QueryRow(ctx, "SELECT current_database()").Scan(&actual); e != nil || actual != cfg.Database {
			return errors.New("refusing unexpected database")
		}
		tag, e := tx.Exec(ctx, fixtures.InsertUsers, count)
		if e != nil {
			return fmt.Errorf("seed users (apply migrations first): %w", e)
		}
		n = tag.RowsAffected()
		return nil
	})
	return n, err
}
