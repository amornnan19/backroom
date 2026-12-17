// Command seed loads the development data into the local database.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/database"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

func main() {
	if err := run(context.Background(), os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// check applies the guards and returns the database URL to use. Its errors
// never contain the URL.
func check(getenv func(string) string) (string, error) {
	if getenv("APP_ENV") == "production" {
		return "", errors.New("refusing to seed: APP_ENV is production")
	}
	dbURL := getenv("DATABASE_URL")
	if dbURL == "" {
		return "", errors.New("DATABASE_URL is required")
	}
	if getenv("SEED_FORCE") == "1" {
		return dbURL, nil
	}
	u, err := url.Parse(dbURL)
	if err != nil || u.Hostname() == "" {
		return "", errors.New("refusing to seed: cannot read the host from DATABASE_URL (SEED_FORCE=1 overrides)")
	}
	if host := u.Hostname(); host != "127.0.0.1" && host != "localhost" {
		return "", fmt.Errorf("refusing to seed: database host %q is not 127.0.0.1 or localhost (SEED_FORCE=1 overrides)", host)
	}
	return dbURL, nil
}

func run(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	dbURL, err := check(getenv)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	pool, err := database.Open(ctx, dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := seed.Run(ctx, pool); err != nil {
		return err
	}
	counts, err := seed.Counts(ctx, pool)
	if err != nil {
		return err
	}
	parts := make([]string, 0, len(seed.Tables))
	for _, table := range seed.Tables {
		parts = append(parts, fmt.Sprintf("%s=%d", table, counts[table]))
	}
	fmt.Fprintln(stdout, "seeded:", strings.Join(parts, " "))
	return nil
}
