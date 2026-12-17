// Package testdb gives each test its own migrated PostgreSQL database.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/amornnan19/backroom/apps/api/migrations"
)

// New creates a database named bk_test_<random hex> through
// TEST_DATABASE_URL, applies every migration, and returns a pool on it. The
// database is dropped when the test ends.
//
// When TEST_DATABASE_URL is unset the test is skipped, unless REQUIRE_DB=1,
// which makes it fail so a missing database cannot pass silently.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()

	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		if os.Getenv("REQUIRE_DB") == "1" {
			t.Fatal("TEST_DATABASE_URL is not set and REQUIRE_DB=1")
		}
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("random database name: %v", err)
	}
	name := "bk_test_" + hex.EncodeToString(suffix)

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to TEST_DATABASE_URL: %v", err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}

	// Registered before anything else can fail, so no failure leaks the database.
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		conn, err := pgx.Connect(cctx, adminURL)
		if err != nil {
			t.Errorf("connect to drop %s: %v", name, err)
			return
		}
		defer conn.Close(cctx)
		if _, err := conn.Exec(cctx, "drop database "+name+" with (force)"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})

	cfg, err := pgxpool.ParseConfig(adminURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	// Cleanups run last in, first out: the pool closes before the drop.
	t.Cleanup(pool.Close)

	if err := Migrate(ctx, pool, true); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return pool
}

// Migrate moves the database all the way up, or all the way down. It uses a
// goose provider rather than goose's package-level state, so parallel tests do
// not share settings.
func Migrate(ctx context.Context, pool *pgxpool.Pool, up bool) error {
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		return err
	}
	if up {
		_, err = provider.Up(ctx)
		return err
	}
	_, err = provider.DownTo(ctx, 0)
	return err
}
