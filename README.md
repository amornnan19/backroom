# Backroom

Multi-branch retail back office: a Go API and a Refine (Ant Design) admin panel.
The full specification is in [docs/spec.md](docs/spec.md).

## Layout

```
apps/
  api/     Go API. Sole writer to PostgreSQL; owns all migrations.
  admin/   Refine + Ant Design admin SPA. Holds no business rule.
docs/
  spec.md
```

A customer-facing client is planned as a further app under `apps/`. Its public
routes will live in `apps/api` beside the admin routes, so one Go module holds
every business rule. Both are out of scope for the current spec.

## Getting started

Needs Go 1.27, Docker with Compose, and `make`.

```
make env      # create .env from .env.example
make db-up    # start PostgreSQL 18 on 127.0.0.1:54320 and wait for it
make run      # run the API on 127.0.0.1:8080
```

Then `curl 127.0.0.1:8080/readyz` returns `{"status":"ready"}`.

`make help` lists every target. `make test` and `make check` need no database.
`make db-reset` deletes the local database volume. `make migrate` applies the
schema and `make seed` loads development data (seeded staff cannot log in yet).

`make` reads `.env`, and a value there wins over the same variable exported in
the shell. To override one for a single run, pass it as an argument:
`make seed APP_ENV=production` (which the seed refuses), not
`APP_ENV=production make seed`.

The database credentials in `compose.yaml` and `.env.example` are for the
local container only. Real configuration goes in `.env`, which git ignores.

## Rules that hold across apps

- Only `apps/api` runs migrations and writes to the database.
- `apps/admin` talks to the API over HTTP only; it never imports API code.
- The OpenAPI document in `apps/api` is the contract; `apps/admin` generates
  its TypeScript types from it.
