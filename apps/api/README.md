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

## Errors and request helpers (`internal/httpx`)

Every error response has one shape, the one Refine's `HttpError` understands:

```json
{ "statusCode": 422, "message": "Validation failed",
  "errors": { "sku": ["SKU already exists"] } }
```

`errors` appears only for field errors. Handlers return an error and let
`httpx.Handle` (or `httpx.WriteError`) map it:

| Error | Response |
|---|---|
| `*httpx.Error` | its own status and message |
| `pgx.ErrNoRows` | 404 |
| PostgreSQL `23505` unique violation | 409 `already exists` (422 on a field through `MapConstraint`) |
| `23503` foreign key, `23514` check | 422 `Validation failed`, no fields (422 on a field through `MapConstraint`) |
| `23502` not null | 422 on the column, message `is required`, and a warn log: API validation missed the field. API field names equal column names by convention |
| `23001` restrict violation | 409 `record is in use` |
| `40001`, `40P01` | 409 `please retry` |
| request cancelled by the client | 499 `client closed request`, debug log |
| anything else | 500 `internal server error` |

The real cause of a 5xx is logged with the request id and never sent. 4xx are
not logged by the helpers; the access log has the status, which is 499 for a
request the client abandoned.

Constraints are mapped by the handler that knows its fields:

```go
var productConstraints = httpx.ConstraintFields{
	"products_sku_key": {Field: "sku", Message: "SKU already exists"},
}
// in a handler returning error:
return httpx.MapConstraint(err, productConstraints)
```

`MapConstraint` turns a `23505`, `23503` or `23514` on a listed constraint into
a 422 on that field and returns any other error unchanged, so `Handle` stays
the single exit.

`httpx.DecodeJSON` requires `Content-Type: application/json` (415), limits the
body to 1 MiB (413), and rejects `null`, unknown fields, wrong types, empty
bodies and trailing data (400) without echoing the input. `httpx.NewValidator`
collects field messages (`Add`, `Check`, `Required`) and `Err()` returns the
422.

`httpx.UpdateOutcome(rows, exists)` turns the row count of a versioned UPDATE
into nil, 409 (stale version) or 404; more than one row, or a negative count,
is a 500. No resource has an update endpoint yet, so the "stale version returns
409" rule is proven at the helper level here and end to end by the first
update endpoint.

### Rules for handler authors

- Return errors through `httpx.Handle`. Never put `err.Error()` or any
  database or decoder text into a response message.
- Parse and validate ids before running SQL: a malformed uuid that reaches
  PostgreSQL becomes a 500.
- Versioned update: run `UPDATE ... WHERE id = $1 AND <tenant filter> AND
  version = $n`. Only when it affects 0 rows, compute `exists` with a SELECT in
  the same transaction using the same tenant filter. Never pre-check, and never
  drop the tenant filter: a record of another branch must stay a 404.
- `pgx.ErrNoRows` maps to 404 for the main resource only. Wrap a failed
  secondary lookup in `httpx.Internal`.
- 499 is what the access log shows for a request the client abandoned.

## Lists (`internal/listquery`)

Every list endpoint turns Refine's `getList`, `getMany` and the cursor lists
into SQL with `listquery.Parse`. sqlc cannot express a dynamic `WHERE`, so list
queries are built here and run with pgx. SQL text comes only from the strings
in the resource definition (constants we write) and the fixed operator
templates; a client never names a column or an operator in SQL, it picks one
from the allowlist by exact lookup, and every client value is a bound
parameter. Nothing formats a client string into SQL.

There is no route yet: handlers arrive with the resources.

### Parameters

| Mode | Chosen by | Parameters | Order |
|---|---|---|---|
| many | `ids` | `ids=<uuid>,<uuid>`, 1 to 100, duplicates removed; no other list parameter | id ascending, no limit |
| cursor | `cursor` (empty for the first page) | `cursor`, `per_page`, `filters`; needs `AllowCursor`; `sort` and `page` are rejected | id descending |
| page | neither | `page` (from 1), `per_page` (default 20, 1 to 100; `0` is invalid), `sort`, `filters`; needs `AllowPage` | `sort`, then the id |

- `sort=-created_at,name`: at most 3 keys, each `Sortable`, no repeats, `-` for
  descending. The id column is always the last key, in the direction of the
  first, so pages never overlap. Without `sort`, `DefaultSort` and then id
  descending.
- `(page - 1) * per_page` above 100000 is a 422: page deeper through filters or
  the cursor.
- The cursor is opaque (base64url of `{"id":"<uuid>"}`). The query fetches
  `per_page + 1` rows; `listquery.Page` drops the extra one and returns the next
  cursor, `""` on the last page. Cursor mode has no total, and `Count` panics
  there.
- `filters` is the JSON of `CrudFilters`, at most 8192 bytes, groups nested at
  most 3 deep, at most 20 conditions, string values at most 200 characters,
  `in`/`nin` lists of 1 to 100 items, no empty group, no keys other than
  `field`, `operator` and `value`. The top level is AND.
- A parameter given twice is a 422. Parameters that are not list parameters are
  ignored, so a handler can read its own (`resource`, `record_id`).
- Every error is a 422 keyed by the parameter (`filters`, `sort`, `page`,
  `per_page`, `cursor`, `ids`). A message names a field or operator only when it
  is in the allowlist; an unknown field is `unknown field`, never echoed.

### Operators and values

| Type | Operators |
|---|---|
| Text | `eq ne eqs nes in nin contains ncontains containss ncontainss startswith nstartswith startswiths nstartswiths endswith nendswith endswiths nendswiths null nnull` |
| Int, Money, Time | `eq ne lt gt lte gte in nin between nbetween null nnull` |
| UUID, Enum | `eq ne in nin null nnull` |
| Bool | `eq ne null nnull` |

`ina` and `nina` are not supported. A field's `Ops` can narrow its type's list.
Values are converted strictly before SQL: a UUID is the 36-character form;
Int (32-bit) and Money (64-bit) are a JSON integer or a string of digits with
an optional `-`; Bool is `true`/`false` or those strings; Time is RFC 3339
with a zone (a bare `YYYY-MM-DD` is rejected, because reading it as UTC would
shift a Bangkok day by seven hours); Text is a string without NUL; an Enum
value must be in `Enum`. A wrong type is a 422 on `filters`, never a database error.

- `eq` and `eqs` are plain equality, case-sensitive; the case-insensitive
  `contains`, `startswith` and `endswith` use `ilike`, the `s` variants `like`.
  `%`, `_` and `\` in the value match literally.
- **NULL:** the negative operators (`ne`, `nes`, `nin`, `nbetween` and every
  `n...` text operator) include rows where the column is NULL: "not X" means
  every row that is not X. `ne` is `is distinct from`. `null` and `nnull` ignore
  the value.

### Defining a resource

```go
var products = listquery.Resource{
	Fields: map[string]listquery.Field{
		"sku":         {Column: "p.sku", Type: listquery.Text, Sortable: true},
		"status":      {Column: "p.status", Type: listquery.Enum, Enum: []string{"draft", "active", "archived"}},
		"price":       {Column: "p.price", Type: listquery.Money, Sortable: true},
		"category.id": {Column: "p.category_id", Type: listquery.UUID},
	},
	DefaultSort: []listquery.Sort{{Field: "sku"}},
	IDColumn:    "p.id",
	AllowPage:   true,
}

// a test: products.Validate() must return nil

q, err := listquery.Parse(r.URL.Query(), products)
if err != nil {
	return err // a 422 from httpx
}
from := "products p"
base := listquery.Cond{SQL: "p.status <> $1", Args: []any{"archived"}} // your own filter, $1..$k
sql, args := q.Select("p.id, p.sku, p.price", from, base)
// run sql with args through pgx, then:
countSQL, countArgs := q.Count(from, base)
// httpx.WriteList(w, rows, total)
```

`Select` and `Count` number the placeholders after `base.Args`. `Where`,
`OrderBy` and `LimitOffset` return the single clauses (`where ...`,
`order by ...`, `limit ... offset ...`) for a query that needs a different shape.
`columns` and `from` are trusted text from the handler, never from the request.

Responses: `httpx.WriteList(w, data, total)` writes `{"data":[...],"total":n}`,
`httpx.WriteCursorList(w, data, next)` writes `{"data":[...],"next_cursor":...}`
(`null` when `next` is empty) and `httpx.WriteMany(w, data)` writes
`{"data":[...]}`. An empty or nil slice is `[]`, never `null`.
