// Package database opens the PostgreSQL connection pool.
package database

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Open builds a pool without connecting: the first connection is made on
// first use, so the process can start while the database is down. The URL is
// never echoed in an error.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("parse DATABASE_URL: invalid connection string")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("create database pool failed")
	}
	return pool, nil
}
