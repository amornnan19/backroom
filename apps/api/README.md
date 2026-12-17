# api

Go API for the back office app. This is the skeleton: configuration, logging,
a PostgreSQL pool, health endpoints and graceful shutdown. Migrations, sqlc,
auth and the `/api/v1` routes come in later issues.

See [docs/spec.md](../../docs/spec.md): section 3 (stack), section 4 (domain
model and rules), section 5 (API conventions), section 9 (tests).

## Versions (checked 2026-12-17)

| Thing | Version | Notes |
|---|---|---|
| Go | 1.27 (local toolchain 1.27.4) | |
| `github.com/jackc/pgx/v5` | v5.13.0 | the only direct dependency; needs Go 1.25+ |
| `sqlc` | v1.31.1 | not used yet, recorded only |
| `goose` | v3.30.2 | not used yet, recorded only |
| PostgreSQL | 18 (spec minimum) | not started by this module |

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
appending an error body. The access log never records headers, query strings
or bodies.

## Shutdown

`SIGINT` or `SIGTERM` stops accepting connections and waits up to
`SHUTDOWN_TIMEOUT` for requests in flight. If they do not finish, their
contexts are cancelled, the connections are closed and the process exits with
status 1. A second signal terminates the process at once.
