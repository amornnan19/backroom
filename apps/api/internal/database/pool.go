// Package database opens the PostgreSQL connection pool.
package database

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// statementTimeout is set on every connection of the pool, so an expensive
// list filter cannot hold a connection (and a pool slot) indefinitely. A
// statement that runs longer fails with SQLSTATE 57014, which httpx answers as
// 503 `server busy`.
const statementTimeout = 15 * time.Second

// Open builds a pool without connecting: the first connection is made on
// first use, so the process can start while the database is down. The URL is
// never echoed in an error.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return open(ctx, url, statementTimeout)
}

// open is Open with the statement timeout as a parameter, so a test can use a
// short one.
func open(ctx context.Context, url string, timeout time.Duration) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("parse DATABASE_URL: invalid connection string")
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(timeout.Milliseconds(), 10)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("create database pool failed")
	}
	return pool, nil
}
