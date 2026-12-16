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

## Rules that hold across apps

- Only `apps/api` runs migrations and writes to the database.
- `apps/admin` talks to the API over HTTP only; it never imports API code.
- The OpenAPI document in `apps/api` is the contract; `apps/admin` generates
  its TypeScript types from it.
