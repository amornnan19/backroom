# api

Go API for the back office app. This is the skeleton: configuration, logging,
a PostgreSQL pool, health endpoints, graceful shutdown and the database schema
(migrations and sqlc). Auth and the `/api/v1` routes come in later issues.

See [docs/spec.md](../../docs/spec.md): section 3 (stack), section 4 (domain
model and rules), section 5 (API conventions), section 9 (tests).

## Versions (checked 2026-12-17)

| Thing | Version | Notes |
|---|---|---|
| Go | 1.27 (local toolchain 1.27.4) | |
| `github.com/jackc/pgx/v5` | v5.13.0 | needs Go 1.25+ |
| `sqlc` | v1.31.1 | generates `internal/dbgen` |
| `goose` | v3.30.2 | migrations; pinned in the root `Makefile` and in `go.mod`, keep both equal |
| `github.com/google/uuid` | v1.6.0 | UUIDv7 ids (`uuid.NewV7`) |
| PostgreSQL | 18 (spec minimum) | `compose.yaml` starts it; `uuidv7()` needs 18 |

## Configuration

All configuration comes from environment variables. Every invalid value is
reported at startup, by variable name; the value of `DATABASE_URL` is never
logged or returned.

| Variable | Default | Rule |
|---|---|---|
| `APP_ENV` | `development` | `development`, `test` or `production` (production logs JSON) |
| `HTTP_ADDR` | `:8080` | listen address |
| `DATABASE_URL` | none | required, PostgreSQL connection string |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `SHUTDOWN_TIMEOUT` | `15s` | Go duration, greater than zero |

## Run and test

```sh
DATABASE_URL=postgres://user:pass@127.0.0.1:5432/backroom go run ./cmd/api
go test -race ./...
```

The process starts even when the database is down (the pool connects lazily),
so the health endpoints can report it. An unparseable `DATABASE_URL` stops it.
`SIGINT` and `SIGTERM` trigger a graceful shutdown.

## Database

Plain SQL goose migrations live in `migrations/` (`00001_core.sql` to
`00006_audit.sql`), embedded for Go through `migrations.FS`. Invariants are in
the database: `CHECK`, `UNIQUE`, foreign keys, and triggers that make
`stock_movements` and `audit_logs` append-only. Ids are `uuid` with
`default uuidv7()`; the API bumps `updated_at` and `version` in its own
`UPDATE` statements.

```sh
make db-up        # PostgreSQL 18 on 127.0.0.1:54320
make migrate      # apply migrations (goose v3.30.2, via DATABASE_URL)
make migrate-down # roll back one migration (local database only)
make generate     # sqlc: queries/*.sql + migrations -> internal/dbgen
make generate-check
```

`migrate-down` refuses unless the host in `DATABASE_URL` is `127.0.0.1` or
`localhost`; `make migrate-down FORCE=1` overrides that on purpose.

The generated code in `internal/dbgen` is committed; `make check` fails when
it is out of date. goose is pinned twice, in the root `Makefile` and in
`go.mod` (used by the tests): change both together.

Database tests use `internal/testdb`, which creates a throwaway database
`bk_test_<hex>` through `TEST_DATABASE_URL`, migrates it and drops it
afterwards. Without `TEST_DATABASE_URL` they skip, so `make test` needs no
database. `REQUIRE_DB=1` turns the skip into a failure. `make test-db` sets
both from `DATABASE_URL` and runs everything with `-count=1`.

## Seed data

`make seed` loads development data: 2 branches (`BKK`, `CNX`), 3 roles, 6
staff, a 3-level category tree, 6 products with 12 variants, suppliers,
customers, purchase orders and orders in every status, a stock ledger, the
stock levels derived from it, and a few audit log rows. The data is one SQL
file, `internal/seed/seed.sql`, run in one transaction. It is repeatable: every
row has a fixed id and an `on conflict do nothing` insert, so a second run
changes nothing. Stock levels are never typed by hand; they are summed from the
movements.

`cmd/seed` refuses to run when `APP_ENV=production`, and refuses unless the
host in `DATABASE_URL` is `127.0.0.1` or `localhost` (`SEED_FORCE=1` overrides
the host check, never the production one). It never prints the URL.

Seeded staff cannot log in: their `password_hash` is `!`, which matches no
hashing scheme. The scheme is decided in issue #6, which replaces these. All
emails use the reserved `.test` domain and phone numbers are fake.

Tests can call `seed.Run(ctx, pool)` on a database from `testdb.New`.

## Health endpoints

| Endpoint | Meaning | Response |
|---|---|---|
| `GET /healthz` | liveness: the process is serving | always 200, `{"status":"ok","database":"up"}` or `{"status":"ok","database":"down"}` |
| `GET /readyz` | readiness: the database answers | 200 `{"status":"ready"}`, or 503 `{"statusCode":503,"message":"database unavailable"}` |

Both accept `GET` and `HEAD`. Any other method returns 405
`{"statusCode":405,"message":"method not allowed"}` with `Allow: GET, HEAD`.
Unknown paths return 404 in the same error shape.

`/healthz` pings the database with a 2-second budget, so a liveness probe
timeout must be above 2 seconds, or a slow database makes the probe fail.

## Requests

Every response carries an `X-Request-Id` header. An incoming one is reused if
it is 1 to 64 characters of `A-Z a-z 0-9 _ -`; otherwise a new id is made.

Middleware, outermost first: request id, access log, panic recovery. The access
log wraps the recovery, so a recovered panic is logged as a 500. If a handler
panics after it has started the response, the connection is cut rather than
appending an error body. A request that ended by aborting the connection is logged with `aborted=true`;
other requests have no such attribute. The access log never records headers, query strings
or bodies.

## Shutdown

`SIGINT` or `SIGTERM` stops accepting connections and waits up to
`SHUTDOWN_TIMEOUT` for requests in flight. If they do not finish, their
contexts are cancelled, the connections are closed and the process exits with
status 1. A second signal terminates the process at once.

After the server has stopped, the database pool is closed with a 5-second
limit. If it does not close in time (a connection is still held), a warning
`database pool close timed out` is logged and the process exits with status 1,
even when the HTTP shutdown was clean.
