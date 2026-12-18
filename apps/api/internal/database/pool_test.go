package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// databaseURL returns TEST_DATABASE_URL, or skips (fails under REQUIRE_DB=1)
// like testdb.New. The tests only run SELECT and SHOW statements, so they use
// the server's own database and need no throwaway one.
func databaseURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		if os.Getenv("REQUIRE_DB") == "1" {
			t.Fatal("TEST_DATABASE_URL is not set and REQUIRE_DB=1")
		}
		t.Skip("TEST_DATABASE_URL is not set")
	}
	return url
}

func TestOpenSetsTheStatementTimeout(t *testing.T) {
	ctx := context.Background()
	pool, err := Open(ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var got string
	if err := pool.QueryRow(ctx, `show statement_timeout`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "15s" {
		t.Errorf("statement_timeout = %q, want 15s", got)
	}
}

func TestSlowStatementIsCancelled(t *testing.T) {
	ctx := context.Background()
	pool, err := open(ctx, databaseURL(t), 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	start := time.Now()
	_, err = pool.Exec(ctx, `select pg_sleep(5)`)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "57014" {
		t.Fatalf("pg_sleep(5) error = %v, want SQLSTATE 57014", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the statement ran %v: the timeout did not apply", took)
	}
	// The connection is still usable.
	if _, err := pool.Exec(ctx, `select 1`); err != nil {
		t.Errorf("the pool is unusable after a timeout: %v", err)
	}
}

func TestOpenRefusesABadURLWithoutEchoingIt(t *testing.T) {
	_, err := Open(context.Background(), "postgres://user:hunter2@bad host/db")
	if err == nil {
		t.Fatal("want an error")
	}
	if got := err.Error(); got != "parse DATABASE_URL: invalid connection string" {
		t.Errorf("error = %q", got)
	}
}
