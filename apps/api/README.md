# api

Go API for the back office app. This is the skeleton: configuration, logging,
a PostgreSQL pool, health endpoints, graceful shutdown, the database schema
(migrations and sqlc), session authentication (`/api/v1/auth`), suppliers
(`/api/v1/suppliers`), the category tree (`/api/v1/categories`) and products with
their variants (`/api/v1/products`), image uploads (`/api/v1/uploads`) and the first
tenant-scoped resources: stock levels (`/api/v1/stock-levels`, read-only), the stock
ledger (`/api/v1/stock-movements`) and stock adjustments (`/api/v1/stock-adjustments`).
The other resources come in later issues.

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
| `github.com/getkin/kin-openapi` | v0.154.0 | validates `openapi.yaml` and the contract tests; imported by tests only |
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
| `COOKIE_SECURE` | `true` | `true` or `false`; `false` is refused when `APP_ENV=production` |
| `TRUST_PROXY` | `false` | `true` or `false`; read the client address and scheme from `X-Forwarded-For` and `X-Forwarded-Proto` (see Authentication) |
| `ALLOWED_ORIGINS` | empty | comma-separated origins (`https://admin.example.com`) accepted by the origin check besides the request's own |
| `PUBLIC_URL` | `http://127.0.0.1:5173` | http(s) address of the admin SPA, used in reset links |
| `MAILER` | `none` | `none` or `log`; `log` is refused when `APP_ENV=production` |
| `UPLOAD_DIR` | `var/uploads` | directory the uploaded images are stored in, relative to the working directory; required when `APP_ENV=production`. Created with mode 0750 at start-up, which fails when it cannot be created or written to |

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
`stock_movements` and `audit_logs` append-only and keep `stock_levels.on_hand`
equal to the sum of the movements (see Stock ledger). Ids are `uuid` with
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
staff, a 3-level category tree (`position` numbered among siblings), 6 products with 12 variants, suppliers,
customers, purchase orders and orders in every status, a stock ledger, the
stock levels derived from it, and a few audit log rows. The data is one SQL
file, `internal/seed/seed.sql`, run in one transaction. It is repeatable: every
row has a fixed id and an `on conflict do nothing` insert, so a second run
changes nothing. Stock levels are never typed by hand: the seed inserts the
movements and the ledger trigger makes the levels (created at 0 first, so they
keep a stable id).

`cmd/seed` refuses to run when `APP_ENV=production`, and refuses unless the
host in `DATABASE_URL` is `127.0.0.1` or `localhost` (`SEED_FORCE=1` overrides
the host check, never the production one). It never prints the URL.

Every seeded staff account can log in with the development password
`backroom-dev-password` (`seed.DevPassword`), for example
`owner@backroom.test`. The SQL inserts the placeholder hash `!`; after it,
`seed.Run` gives every staff row that still has `!` a real Argon2id hash of
that password (one hash per call, so the accounts share a salt; the password is public) and leaves rows that already have a real
hash alone, so the seed stays repeatable. `former@backroom.test` is inactive and
cannot log in. The password is public and only for these `.test` accounts: never
use it anywhere else. All emails use the reserved `.test` domain and phone
numbers are fake.

Tests can call `seed.Run(ctx, pool)` on a database from `testdb.New`.

## OpenAPI

`openapi.yaml` (OpenAPI 3.0.3, hand-written) describes everything the API
serves: the paths are the served paths, and the document also defines the
shared components for the resources to come (the error shape, the list and
envelope schemas, the list parameters, the `X-CSRF-Token` and `X-Branch-Id`
headers, the common error responses). The admin SPA generates its types from
it. It is not served over HTTP.

`internal/contract` (tests only, using `kin-openapi`) fails when the document
and the code disagree:

- the document is valid OpenAPI, and every operation has a unique camelCase
  `operationId`, a summary, a tag and the error statuses its kind can return;
- the routes agree both ways: routes are registered through `httpx.Router`
  (`httpserver.Build` returns them), and the set of method and path must equal
  the document's. `HEAD` on the health endpoints is the one exception, left
  out on both sides;
- real requests through the real router, against a throwaway database, are
  checked (request, status, headers, body) against the document, and a
  documented response that no test triggers fails the test. Response schemas
  have `additionalProperties: false`, so a field the handler adds but the
  document lacks fails.

A route and its documentation land in the same change: register routes with
`httpx.Router.Handle`, add the path to `openapi.yaml`, and add the request that
triggers each documented response to `internal/contract`. `make check` runs the
tests that need no database; `make test-db` runs all of them.

## Tenancy

Branch resources (`stock_levels`, `stock_movements`, and later purchase orders and
orders) are tenant-scoped: the active branch is the `X-Branch-Id` header, and
`internal/tenant` checks it on every request. Global resources (products,
categories, suppliers, uploads) do not run the check and ignore the header,
valid or not.

- **Register a tenant route** with `httpx.Router.HandleTenant` on a router from
  `WithGuard(access.New(...))` (see `cmd/api`). The one wrapper is session,
  then CSRF, then the branch check, then the permission check, so a tenant
  route cannot be registered without it. `Router.Routes()` reports each route's
  `Tenant` flag, and the contract test requires the `BranchId` parameter in
  `openapi.yaml` on exactly those routes and sends each of them no header (400)
  and a branch the caller cannot use (403).
- **The scope.** The middleware puts a `tenant.Scope` in the context
  (`tenant.FromContext`): `BranchID()`, `RoleID()` and `Has(permission)`. Nothing else can build a
  non-zero `Scope`. The zero `Scope` fails closed: its `BranchID()` is
  `uuid.Nil`, which matches no row, and an insert refuses it.
- **Rule 1, lists.** A `listquery.Resource` with a `BranchColumn` is listed
  only through `SelectScoped` and `CountScoped`, which `AND` the branch outside
  every filter and `or` group; `Select` and `Count` return a 500 for it, and the
  scoped ones for a resource without one.
- **Rule 2, records.** A lookup, update or delete of a tenant-scoped row takes
  `(id, branch_id)` in one statement. `make check` runs a test that reads
  `queries/*.sql` and fails for a statement on a table in `tenant.Tables`
  without a `branch_id` predicate. The test strips comments and string
  literals, then requires, for every tenant table in the statement under each
  alias, `<alias>.branch_id = <parameter or a scoped alias's branch_id>` as a
  top-level `and` term of a `where` or an inner `join ... on` of the level that
  introduces it (an unqualified `branch_id = $n` only when the statement names
  one tenant table once; a top-level `or` in a `where` or `on` is refused). An
  insert satisfies its target with `branch_id` in the column list, and every
  other tenant table in it still needs a predicate. A child table passes by
  joining its parent, or by `exists (select ... where parent.id = child.fk and
  parent.branch_id = $n)`, with the parent scoped. The test reads this
  project's query style, not SQL: for a `union`, an insert into a child table,
  a second `;`, a tenant table it cannot place, or a statement without a
  `-- name: X :kind` line it fails with "too complex", and the query goes in
  the test's `exempt` map with a reason.
- **The isolation suite** (`internal/contract/isolation_test.go`) is driven
  from the route table: every tenant route is called in branch A with the id
  of a record of branch B (404, record unchanged; the same call in B succeeds),
  every list is checked for leaks in page, cursor, `ids` and match-all `or`
  group modes with `total` equal to A's count, and a caller of A only gets the
  same 403 for B as for an unknown branch. A new route of a known resource
  needs nothing. A new branch resource needs its URL segment in
  `tenant.Resources` and an entry in `isolationFixtures`
  (`isolation_fixtures_test.go`: a `create` for a record in a branch, the path
  placeholders, `matchAll`); without it the suite fails and says what to add.
  A route under a `tenant.Resources` segment that is not `HandleTenant` fails
  too. A tenant route that is a `POST` to a path with no record id is a
  *create route*: the suite calls it in branch A with a valid body and checks
  that every new row carries A and that B's rows in the fixture's `tables` are
  unchanged, then sends the same body with `branch_id` of B (400, nothing
  written anywhere). It needs `tables` and a `createBody` in the fixture. Any
  other tenant route with no record id that is not a `GET` list has no check
  yet and fails the suite until one is written.
- **Answers.** 400: the header is missing, empty, not a uuid or sent twice. 403
  `no access to this branch`: the branch does not exist, is inactive or is not
  assigned to the staff member (one answer for the three, so existence is not
  revealed; the assignment is read on every request). 404: the record does not
  exist or belongs to another branch, never a 403. The access log line of a
  tenant route carries `branch_id`.

## Permissions (`internal/perm`, `internal/access`, `internal/roles`)

Every route names what it needs when it is registered; the check runs in one
middleware the router builds, not in a handler. Order: session (401), CSRF
(403), branch (tenant routes), permission (403 `forbidden`, the same for every
permission), then the handler's own validation. Permissions are read on every
request and cached nowhere, so a changed role takes effect on the next one.

- **Declare a route.** `r.Handle(method, path, access, handler)` and
  `r.HandleTenant(...)` take an `httpx.Access`: `Require("products:list")` (any
  of several if given several), `InPathBranch("staff:edit")` (the permission in
  the branch of the `{branchId}` path segment), or, for a route with no
  permission, `Public("why")` / `AnyStaff("why")`. A zero `Access`, a `Require`
  on a router without `WithGuard`, or a `HandleTenant` with anything but
  `Require` panics at start-up. `openapi.yaml` carries the same declaration as
  `x-permission` on every operation (a string, a list for "any of", `public` or
  `any-staff`) and a `403`; the contract tests compare both ways and send every
  route that declares a permission to a staff member whose role grants nothing,
  expecting 403.
- **Which role counts.** A tenant route: the role in the branch of
  `X-Branch-Id` (`tenant.Scope`, read by the same query as the branch check). A
  global resource (products, categories, suppliers, uploads, roles): the
  caller holds a permission when any assignment to an **active** branch grants
  it; the header is ignored.
- **The catalogue** is `internal/perm`: every `resource:action` a role can
  hold, in display order (`GET /permissions`, needs `roles:list`). A role may
  hold only these strings; the seed's roles are checked against it.
- **No escalation.** A request that adds a permission to a role (all of them on
  create) must add only ones the caller holds themselves, read in the same
  transaction, and so must one it removes; otherwise 422 on `permissions`
  (without that a caller could strip a colleague's role and then demote them).
  Deleting a role removes all its permissions, so the caller must hold every
  one (the same 422).
  Assigning a role (`PUT /staff/{staffId}/branches/{branchId}`) needs every
  permission of the role in the caller's own role in that branch. Nobody
  changes or removes their own assignment.
- **Nobody changes someone who holds more than they do.** What the target
  holds, in the scope of the change, must all be held by the caller there, else
  422 `holds a permission you do not hold` (on `role_id`, `is_active` or, for an
  invitation, `id`). Replacing or removing an assignment in branch B compares
  the target's current role in B with the caller's role in B; deactivating or
  reactivating (`PATCH /staff/{id}`) compares the any-branch unions; resending
  or revoking an invitation compares its role with the caller's role in its
  branch, and needs `staff:create` there, as creating one does (403
  otherwise). The helper is `roles.Holds`. Each assignment in `GET /staff` and
  `GET /staff/{id}` says whether the caller may change it (`editable`, with a
  `reason`: `not_in_branch`, `holds_more` or `self`), from one extra statement
  for the caller's per-branch permissions; the write routes enforce the rules
  either way.
- **Nobody locked out.** A role update or an assignment change that would leave
  no active staff member (active branch) holding both `roles:edit` and
  `staff:edit` is refused with 422. Every such write takes the advisory lock
  `roles.lockKey` first (the lock order is: that lock, then row locks), and the
  check runs after the write in the same transaction. Nothing else uses that
  key.
- **A known consequence of the any-branch rule.** Roles are global, so "the
  caller holds it" for a role edit means any active branch. Someone with
  `roles:edit` who holds a branch-scoped permission in one branch can add it to
  a role they hold in another branch. Assigning a role is stricter: it checks
  the caller's role in that branch.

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

Middleware, outermost first: request id, access log, panic recovery, origin
check (see Authentication). The access log wraps the recovery, so a recovered
panic is logged as a 500. If a handler
panics after it has started the response, the connection is cut rather than
appending an error body. A request that ended by aborting the connection is logged with `aborted=true`;
other requests have no such attribute. The access log never records headers, query strings
or bodies.

## Authentication (`internal/auth`)

Staff sign in with email and password. The session is a row in PostgreSQL,
referenced by an opaque cookie, so it can be revoked. All endpoints are under
`/api/v1/auth`, speak JSON and answer through `httpx.Handle`. Every response
carries `Cache-Control: no-store`; a wrong method returns the JSON 405.

| Endpoint | Behaviour |
|---|---|
| `POST /login` `{email, password}` | 200 `{"data": me}` and the cookie. Every identity failure (unknown email, wrong password, inactive staff, unusable stored hash) is the same 401 `invalid email or password`, after the same work: an unknown email is verified against a fixed dummy hash. Email is trimmed and lower-cased, at most 254 bytes. |
| `POST /logout` | 204. Deletes the session and clears the cookie; works without a session. Needs the CSRF header only when a live session is presented. |
| `GET /me` | 200 `{"data": {id, email, name, locale, csrf_token, branches: [{id, code, name, role}]}}`: active branches only, ordered by code. 401 without a live session. |
| `PATCH /me` `{name?, locale?}` | 200 `{"data": me}`. `name` 1 to 100 characters after trimming, no control characters; `locale` is `th` or `en`. Any other key (`avatar`, `email`, ...) is 400: avatars wait for uploads. |
| `GET /permissions` with `X-Branch-Id` | 200 `{"data": {branch_id, role, permissions: [...]}}`, sorted. Missing or malformed header is 422 on `X-Branch-Id`; a branch the member is not assigned to, or an inactive branch, is 403. |
| `POST /password` `{current_password, new_password}` | 204. A wrong current password is 422 on `current_password` and counts as a failure for the account throttle. On success the member's other sessions and any open reset link are deleted; this session stays. |
| `POST /password/forgot` `{email}` | Always 204, whether or not the account exists. The request is queued and answered at once; a worker (2 workers, queue of 64, 15 second budget per job) looks the account up, replaces its open reset link (valid one hour) and hands the link to the mailer, so timing does not reveal the account. Past 3 requests per email in 15 minutes the answer is still 204 and nothing is queued; a full queue also answers 204 and logs `password reset queue full`. |
| `POST /password/reset` `{token, new_password}` | 204. An unknown, used or expired token is 422 on `token` (`is invalid or has expired`, one message for all three), answered after a plain indexed read and without hashing anything: only a live token reaches the Argon2 hash. Every request that passes the format checks counts against the address throttle (`reset:<address>`, 20 per 15 minutes, then 429 with `Retry-After`), checked before the lookup. On success the password is set, the token is used, every session of the member is deleted and the account throttle key is cleared, in one transaction. A weak new password is 422 on `new_password` and leaves the token usable. |

`login` and `PATCH /me` return `me` without `csrf_token`; only `GET /me` returns it.
Invitation acceptance (`register`) is issue #24.

### Cookie and sessions

- Cookie `__Host-backroom_session` (`backroom_session` when
  `COOKIE_SECURE=false`, since the prefix needs Secure; only the configured name
  is read, and clearing uses the same name and attributes): 32 random bytes in
  base64url, `Path=/`, `HttpOnly`, `SameSite=Lax`, `Secure` unless
  `COOKIE_SECURE=false`, `Max-Age` until the session expires, no `Domain`. Only the SHA-256 of the token is stored
  (`sessions.token_hash`); the raw token is never stored or logged.
  `sessions.csrf_token` is stored as text by design: it is only useful together
  with the session cookie, which is stored hashed.
- A session lasts 7 days from login and expires after 12 hours without use.
  `last_seen_at` is written at most once a minute, and only by a request that
  passed the CSRF check. An expired, idle or orphaned
  session (or one of a deactivated member) is deleted when seen, and the response
  clears the cookie. Every login creates a new session and deletes that member's
  expired ones.
- Passwords are Argon2id (`golang.org/x/crypto/argon2`, 19456 KiB, 2 passes, 1
  lane, 16-byte salt, 32-byte key) in PHC form. Verification reads the parameters
  from the stored string, refuses out-of-range ones without computing them, and
  compares in constant time. At most `2 * GOMAXPROCS` Argon2 computations run at
  once; a request waits for a slot with its own context and for at most 3
  seconds: past that it fails with 503 `server busy` and `Retry-After: 5`.
  Login (known or unknown email, so both fail identically), the dummy hash,
  change-password and reset use the same wait. A hash made with other parameters is replaced after
  a successful login. Policy: 10 to 128 characters, at most 512 bytes, not the
  member's email.

### CSRF and origin

- Every unsafe method (`POST PUT PATCH DELETE`) on an authenticated route needs
  `X-CSRF-Token` equal to the session's token (from `GET /me`), otherwise 403
  `invalid csrf token`. Login, forgot and reset are unauthenticated and are
  covered by the origin check and `SameSite=Lax`.
- The origin check runs on every unsafe request, authenticated or not. A present
  `Origin` must be the request's own `scheme://host` or listed in
  `ALLOWED_ORIGINS`, otherwise 403 `cross-origin request refused`; `null` and
  repeated headers are refused. A missing `Origin` is allowed (non-browser
  clients). There is no CORS middleware: serve the admin SPA from the same origin
  as the API.
- The scheme comes from the TLS state. Only with `TRUST_PROXY=true` is
  `X-Forwarded-Proto` believed (its last value), and the client address is the
  last `X-Forwarded-For` entry instead of the connection's address. Set
  `TRUST_PROXY=true` only behind exactly one proxy that appends to those headers:
  behind two hops the last entry is the first proxy's address, so every client
  shares one throttle key (and one lock).

### Throttling

A key counts attempts in a 15 minute window: `acct:<email>` locks at 5 failures,
`ip:<address>` at 20, `forgot:<address>` (every forgot request) at 20. IPv6
addresses are bucketed by /64, IPv4 stays per address. `forgot-acct:<email>`
(every forgot request for that email, whether or not it exists) allows 3. A locked
key answers 429 `too many attempts` with `Retry-After` (seconds) before any
password is checked, and a lock lasts 15 minutes. The attempt is charged in one
transaction before the password is checked, so parallel guesses cannot all pass
the check; a success deletes the account key and gives the address key its
attempt back, and with it the lock that attempt itself caused (it never clears
the failures of that address). `reset:<address>` (every reset request that passes the format checks) allows 20,
like the other address keys. `invitation:<address>` (the public invitation calls
`lookup` and `accept`, whatever the token, once its shape is right) allows 20,
and `inviter:<staff id>` counts the invitations a staff member sends (create and
resend): 20 in an hour, then locked for the hour (`ThrottleInviter`). The
ticker keeps an `inviter:` row for an hour, not the usual 15 minutes. Rows whose window and lock are over are deleted by
a ticker in the handler every 5 minutes (started by `auth.New`, stopped by
`Close`), at most 500 per run, skipping rows another attempt holds, best
effort: an error is logged and the next run tries again. No request waits for it.

Because an attempt is charged before the password is checked, five or more
simultaneous logins for one account can briefly lock it, even when the password
is right. A login whose client disconnects while it waits for a hashing slot
keeps its charge, and so does one answered 503.

Known trade-off: anyone who knows an account's email can keep its login locked
for 15 minutes at a time by failing five times. This is accepted; the address
limit and the short lock bound it.

### Mail

`internal/mailer` has two methods, `SendPasswordReset(ctx, to, link)` and
`SendInvitation(ctx, to, inviteeName, branchName, link)`. `none` (default) logs a
warning that mail is not configured, without the link; `log` logs the link at
info level for development only (neither logs the address or the names). A
mailer error is logged and does not change the answer: the reset still answers
204, and an invitation stays and can be resent. Real delivery is a later issue.
The links are `<PUBLIC_URL>/reset-password?token=<token>` and
`<PUBLIC_URL>/accept-invitation?token=<token>`.

### Staff and invitations (`internal/staff`, `internal/invitations`, `internal/auth`)

`GET /staff`, `GET /staff/{id}` and `PATCH /staff/{id}` (`name`, `is_active`,
versioned) serve the team; `GET /branches` lists every branch for the forms. There
is no route that creates or deletes a staff member: a staff row is made only by
accepting an invitation (`auth/invitations.go`), and the contract test
`TestOnlyAcceptingAnInvitationCreatesStaff` checks that nothing else inserts into
`staff` and that the public routes are the documented ones. A page of the list
reads its assignments in one statement (`ListStaffAssignments`). Deactivating
(`is_active: false`) runs under the roles advisory lock and, in one transaction,
updates the row, deletes the member's sessions, marks their open reset links used
and checks that somebody can still manage roles and staff; nobody deactivates
themselves. Session creation re-reads the staff row `for share`, so a sign-in
racing a deactivation either sees `is_active = false` or has its session deleted.
Deactivating also revokes the open invitations that member sent.

An invitation (`POST /invitations`, `staff:create` in the branch it is for) is
not a staff row. Its token is 32 random bytes in base64url (`auth.NewInvitationToken`),
only its SHA-256 is stored, it is valid 7 days and single use, and it is never
returned by an authenticated endpoint, never logged and never in a path: both
public calls (`POST /auth/invitations/lookup` and `/accept`) take it in the JSON
body. They follow `resetPassword`'s order: shape, throttle, a cheap read of the
token (no hash), the password policy, the Argon2 hash outside any transaction,
then one transaction that locks the invitation, re-checks it (409 `invitation is
no longer valid` if it is not pending, its branch is closed or the address was
taken meanwhile) and inserts the staff row and the assignment; the final mark
carries `token_hash`, so an accept is bound to the token it read (a resend that
commits meanwhile makes it a 409, and the new token still works). Accepting signs
nobody in. An unknown, used, revoked or expired token is one 404 `invitation is
not valid`. An invitation's status (`pending`, `expired`, `accepted`, `revoked`)
is derived, never stored; the list can filter on it. A closed (accepted or
revoked) invitation does not pin its role: `invitations.role_id` is cleared when
the role is deleted and the response shows `role: null`. An open one (pending, or
expired and still resendable) does, by the CHECK `invitations_open_has_role`:
deleting its role is 409 `role has an open invitation`.

### Logging

A successful login logs the staff id; a failed one logs only the request id and
the address. Emails, passwords, tokens, cookies, hashes and reset links are never
logged (the development `log` mailer's link is the one exception).

## Suppliers (`internal/suppliers`)

The first resource, written plainly so the next ones can copy it. Suppliers are
global (no branch). All routes are built with `(*auth.Handler).Authenticated`,
so every one needs a session and the unsafe ones the CSRF token. **There is no
permission check yet**: any signed-in staff member may use them, until roles
arrive with the permissions work (`TODO(#21)` at the registration site).

| Endpoint | Behaviour |
|---|---|
| `GET /suppliers` | 200 `{data, total}` in page mode, default order `name`; `?ids=` answers `{data}`. Sortable: `name`, `email`, `created_at`, `updated_at`. Filterable: those and `phone`. No cursor mode. |
| `GET /suppliers/{id}` | 200 `{data}`; 404 when missing, and for an id that is not a canonical uuid (checked before any SQL). |
| `POST /suppliers` | 201 `{data}`. |
| `PATCH /suppliers/{id}` | 200 `{data}`. A partial update with a required `version`; a stale one is 409 `record was changed by someone else`. |
| `DELETE /suppliers/{id}` | 200 `{data}` (the deleted row), no `version`. A supplier a purchase order refers to is 409 `record is in use`. |

`data` is `id`, `name`, `phone` and `email` (strings or `null`), `version`,
`created_at` and `updated_at`. Validation (422, after trimming): `name`
required, at most 200 characters; `phone` at most 50 characters of digits,
spaces and `+ - ( )`, with at least one digit; `email` at most 254 characters with one `@`, text on both
sides and no white space, stored lower-cased. A blank phone or email is stored
as `null`. A control character (U+0000 to U+001F, U+007F) in `name`, `phone`
or `email` is `contains an invalid character`. In a `PATCH`, an absent field is unchanged and `null` clears `phone`
or `email`; `name` cannot be cleared.

## Categories (`internal/categories`)

The category tree, at most 4 levels deep (a root is depth 1). Global (no
branch), behind `(*auth.Handler).Authenticated` like suppliers, and with no
permission check yet (`TODO(#21)`). `position` is the 0-based index among the
categories with the same parent (migration 00008 renumbered it and added
`check (position >= 0)`); the API keeps each sibling list contiguous from 0.

| Endpoint | Behaviour |
|---|---|
| `GET /categories` | Flat list for selects: 200 `{data, total}` (page mode, default order `name`) or `?ids=`. Sortable: `name`, `position`, `created_at`, `updated_at`. Filterable: those and `parent.id` (`null` finds the roots, `nnull` the rest). |
| `GET /categories/tree` | 200 `{data: [node…]}`: the whole tree, siblings by `position` then `name`. A node is `{id, name, parent_id, position, version, product_count, children}`; `product_count` counts the products directly in the category. More than 5000 categories is a 500 (a guard). |
| `GET /categories/{id}` | 200 `{data}`; 404 for a missing or non-canonical id. |
| `POST /categories` `{name, parent_id?}` | 201 `{data}`, last among its siblings. |
| `PATCH /categories/{id}` `{name, version}` | Rename only, 200 `{data}`; a stale `version` is 409; `parent_id` or `position` is 400 (unknown field). |
| `POST /categories/{id}/move` `{parent_id, position, version}` | 200 `{data}`. `parent_id` `null` is the top level; `position` is the 0-based index among the new siblings, clamped to the end. All three are required. Stale `version` is 409. |
| `DELETE /categories/{id}` | 200 `{data}`, no `version`; a category with subcategories or products is 409 `record is in use`. The siblings left are renumbered. |

`data` is `id`, `name`, `parent_id` (uuid or `null`), `position`, `version`,
`created_at`, `updated_at`. Validation (422): `name` required, at most 100
characters after trimming, no control character; `parent_id` a canonical uuid
or `null` (`must be a valid id`) naming a category that exists (`does not
exist`); `position` 0 or more.

**Tree rules** are checked inside one transaction that first takes
`pg_advisory_xact_lock(treeLockKey)` (`treeLockKey` in `categories.go`, the
ASCII of "categori"). Create, move and delete all take it, so two structural
changes never interleave and the rules hold however many requests arrive at
once. Rename takes no lock: it changes one row's name and version.

- depth: a move that would leave any category deeper than 4 (the moved
  subtree's height counts, not only the moved category), and a create under a
  depth-4 parent, are 422 on `parent_id`: `would nest categories more than 4
  levels deep`.
- cycle: a move under the category itself or one of its descendants is 422 on
  `parent_id`: `cannot be the category itself or one of its descendants`.
- a move renumbers the old and the new sibling list from 0, and bumps
  `version` and `updated_at` of the moved row only. The versioned `UPDATE ...
  WHERE id = $1 AND version = $2` runs after the checks, on a row this
  transaction already holds with `for no key update` (a product insert can
  still check its foreign key to the category); a stale version is a 409 and
  the whole transaction is rolled back.
- delete closes the gap among the remaining siblings; the `on delete
  restrict` keys from children and from products refuse the rest.

**Lock order** (also for any code that later touches `categories`): the
categories advisory lock first, then row locks on `categories`. Nothing else
is locked in these transactions.

## Products (`internal/products`)

Products and their variants, read and written as one document. Global (no
branch), and every route names its permission (see Permissions).

**`cost_price` is a field-level permission (`products:view_cost`).** The
caller's global permissions are read once per request by `access.Guard.Global`
and stored in the context: a handler asks `access.FromContext(ctx)` and
`Has(perm)`, never the database again. Without it:

- the key `cost_price` is absent (not `null`, not `0`) from every product in
  every response: list, show, create, update, the three bulk routes. Any new
  response that embeds a product must go through `representRow(row,
  showCost)`;
- the list's `Resource` is built without the field (`resourceNoCost`), so
  filtering or sorting on it is the 422 an unknown field gets;
- a body that contains the key at all (any value, `null` and `0` included) is
  422 `cost_price: ["is not allowed"]` (bulk: `items.<i>.cost_price`) and
  nothing is written. With the key absent, create stores 0 and update leaves
  the column alone.

The permission is the any-branch union, like the other global permissions. A
request that did not pass `Guard.Global` holds nothing. The contract test
`TestCostPriceIsAbsentFromEveryResponseWithoutViewCost` walks the route table
and scans every products and stock level response for the key; a route added
without an entry in it fails.

| Endpoint | Behaviour |
|---|---|
| `GET /products` | 200 `{data, total}` in page mode, default order `name`; `?ids=` answers `{data}`. Sortable: `sku`, `name`, `status`, `price`, `cost_price`, `category.name`, `created_at`, `updated_at`. Filterable: those and `category.id`. A row has `variant_count`, not the variants. |
| `GET /products/{id}` | 200 `{data}` with `variants` (by SKU); 404 for a missing or non-canonical id. |
| `POST /products` | 201 `{data}`: the product and its 1 to 50 variants, one transaction. |
| `PATCH /products/{id}` | 200 `{data}`. Partial, with a required `version`; a stale one is 409 `record was changed by someone else`. |
| `DELETE /products/{id}` | 200 `{data}`. Only a `draft`: another status is 409 `only draft products can be deleted`; a draft whose variants stock or an order refers to is 409 `record is in use`. |
| `POST`, `PATCH`, `DELETE /products/bulk` | The bulk routes, see below. |

`data` is `id`, `sku`, `name`, `status` (`draft`, `active`, `archived`),
`price` and `cost_price` (integer satang), `category` (`{id, name}`), `image`
(`{id, url}` or `null`, see Uploads), `variant_count`, `version`, `created_at`, `updated_at`, and on a single
product `variants`: `{id, sku, name, price_delta, version}`. `status` is an
ordinary field set through `PATCH`; the rule that status changes only through
a transition endpoint is about orders and purchase orders.

- Validation (422, after trimming): a SKU (product or variant) is upper-cased,
  1 to 64 characters of letters, digits and hyphens starting with a letter or
  digit (the pattern is checked before upper-casing, so `ı` and `ſ` are
  refused); a product SKU and a variant SKU are separate namespaces and two
  variants of one request cannot share one (`is repeated` on the second);
  `name` 1 to 200 characters without control characters; `category_id` a
  canonical uuid of an existing category (`does not exist` otherwise);
  `price` and `cost_price` integers from 0 to 99,999,999,999. A variant's
  `price_delta` is at most 99,999,999,999 in absolute value and `price +
  price_delta` may not be negative, checked against the price in effect after
  the update. A field key of a variant is `variants.<n>.<field>`, `n` from 0.
  A duplicate SKU found by the database is put on the submitted item that
  collides (`variants.<n>.sku`, found by looking the SKUs up after the failed
  statement rolled back), and on `variants` when no item can be named.
- `image_upload_id` is optional on create (absent and `null` mean no image) and
  on `PATCH` is the one field that may be `null`: absent leaves the image alone,
  a uuid sets it, `null` removes it (the upload itself stays). A value that is
  not a canonical uuid is 422 `is not valid`; one that names no upload is 422
  `does not exist`, reported from the foreign key
  (`products_image_upload_id_fkey`), never from a lookup first. `image` is not
  in the list `Resource`: it is neither filterable nor sortable.
- `PATCH`: an absent field is unchanged and none can be `null` (but
  `image_upload_id`). `variants`, when
  present, is the complete new set: an item with an `id` updates that variant
  (an id of another product, or one repeated, is 422 on `variants.<n>.id`),
  an item without one is inserted (an absent `price_delta` is 0), and a
  variant that is absent is deleted. A variant item cannot carry an `id` on
  create. The product's `version` and `updated_at` move on every successful
  update, including one that changes only variants.
- Order inside the update transaction: the versioned `UPDATE products ... where
  id = $1 and version = $n` first; only when it affects no row, `exists` (409
  or 404). Then the variants of the product are locked in ascending id order
  (`for no key update`), the checks that need the stored rows run (foreign ids, the
  negative resulting price; lowering `price` alone below a variant's negative
  difference is 422 on `price`), and only then is a variant row written:
  deletes, then updates (ascending id, only a variant whose values changed is
  bumped), then inserts. A variant that stock or an order refers to cannot be
  deleted: its restrict keys fail with SQLSTATE 23001, answered 409 `record is
  in use`, and the transaction rolls back, so nothing in the request sticks.
- Variants of one product can swap or chain SKUs in one request: before the
  updates, every kept variant whose SKU changes is moved to `~<id>`, a value
  the SKU pattern refuses, and the final values are then written.
- The list is `products p join categories c`, with `variant_count` as a
  correlated subquery: a page costs two statements (rows, total) however many
  rows it holds.

### Bulk routes (`bulk.go`)

`POST`, `PATCH` and `DELETE /products/bulk` are Refine's `createMany`,
`updateMany` and `deleteMany` (spec 5.1) for products only; another resource
gets them when a screen needs them. Every response is `{data: [product, ...]}`
in the order of the request (201 for create, 200 otherwise; a delete answers
with the products as they were, variants included), each product as the single
routes show it.

- All-or-nothing: one transaction, and any refusal rolls all of it back. The
  422 names every offending entry by its 0-based position, `items.<i>.<field>`
  (`items.<i>.variants.<j>.sku` for a variant) or `ids.<i>`, never only the
  first. `items` or `ids` must hold 1 to 500 entries (`is required`, `must have
  at most 500 items`), checked before any SQL. The body limit is 4 MiB
  (`httpx.DecodeJSONLimit`); a larger body is the usual 413, and a body that
  has not arrived within a minute (`SetReadDeadline` before decoding) is a 408
  `request timeout`.
- Errors come in two phases: every validation error of every entry first; the
  database is asked only when all entries are valid, and then every database
  refusal is reported, not only the first.
- Create: each item goes through `cleanCreate`, the validation of `POST
  /products`; a SKU used twice in the batch is `already exists` on the later
  entry. The database is asked entry by entry inside a savepoint, so a taken
  SKU, a missing category or a missing image is reported on the entry that
  holds it, and every such entry is found.
- Update: `variables` holds `status`, `price`, `price_percent` (-99 to 1000,
  two decimals at most; the price becomes `round(price * (100 + percent) /
  100)` on `numeric`, halves away from zero), alone or together except `price`
  with `price_percent`. **No `version` is sent**, so each listed product's
  `version` and `updated_at` move on by one, a product whose values do not
  change included: an edit page opened before the change gets a 409 on its next
  save. `ids.<i>` is refused when it names no product, when the new price is
  above 99,999,999,999 (`price is too large`) or when a variant would sell for
  less than 0. The locks are taken by one statement and the prices checked by a
  second, so the variants are read after any wait for a lock, not before it.
- Delete: every product must be a draft with no stock or order history.
  History is found by deleting each product in a savepoint and reading the
  restrict violation (SQLSTATE 23001), with no query beforehand.
- Locking: only `products` rows, in ascending id order (`order by id for
  update` or `for no key update`), whatever the order of `ids`; two requests
  that list the same products in opposite orders cannot deadlock.
- Limit: bulk create inserts the variants one statement each; batch them
  before the CSV import calls `createMany` with many products.

## Stock ledger (`internal/stock`)

Rule 1 of the spec, "a level always equals the sum of its movements", is kept
by the database, not by discipline. Migration `00012_stock_ledger.sql`:

- an `after insert` trigger on `stock_movements` adds the delta to the level
  of `(branch_id, variant_id)` (creating it at 0 first), bumping `version` and
  `updated_at`. A movement that would break the level's `CHECK`s
  (`on_hand >= 0`, `reserved <= on_hand`) fails with 23514 and the movement is
  not stored;
- a `before insert or update of on_hand, branch_id, variant_id` trigger on
  `stock_levels` refuses (23514, constraint `stock_levels_on_hand_by_ledger`)
  any statement of its own that sets `on_hand`, and, at any depth, any change
  of a level's `(branch_id, variant_id)`, so a level's `on_hand` and key cannot
  be written except by a movement. A level may be inserted at 0, which is how
  the writer creates the row it locks, and `reserved` is not guarded;
- an index `stock_movements (branch_id, id desc)` serves the newest-first list;
- `stock_levels` rows cannot be deleted (23001), like the ledger itself.

The migration repairs a database whose levels were typed by hand: it inserts an
`Opening balance` adjustment for each pair whose level and ledger differ (the
down migration leaves them: the ledger is append-only), then checks the rule
and fails if it still does not hold.

**Writing the ledger.** `stock.Apply(ctx, tx, scope, entries)` is the only code
that inserts into `stock_movements`; every writer (adjustments now, purchase
orders and orders later) calls it inside its own transaction. It: refuses an
empty list, a zero delta, more than 500 entries and the zero `Scope` (500, a
programming error); sorts the distinct variant ids; creates the missing levels
(`insert ... on conflict do nothing`); locks the levels with
`select ... where variant_id = any($2) order by variant_id for update`; checks
in Go that every variant stays `>= 0` and `>= reserved` and otherwise returns
`*stock.Insufficient` (`VariantID`, `OnHand`, `Reserved`, `Delta`, and
`Negative()` to tell the two apart) having written nothing; returns
`*stock.TooLarge` (`VariantID`) when a variant's `on_hand` would pass
2,147,483,647, at the end or at the peak of the call (the adjustment handler
answers 422 on `delta`, `would make stock too large`); inserts the movements
with the positive deltas first, then the negative ones, each in the order
given (the ids are still UUIDv7 in that order), so a `[-5, +10]` on an empty
level succeeds, the check being on the sum of each variant; and returns the levels it touched in ascending
`variant_id`. `Entry.ID` is optional (zero gets a UUIDv7); a caller that needs
to read its movement back sets it. `branch_id` and `staff_id` come from the
`Scope`. Lock order, project-wide: a caller that allocates a document number
locks the `document_counters` row **before** `Apply`; `Apply` then locks levels
in ascending `variant_id`; nothing is locked after it. The tests prove the
order from the statements the database received (a pgx query tracer), and that
two callers with the same variants in opposite orders never deadlock.

The seed must not be run against a database migrated down below version 12 and
then up again: the migration would then repair its levels with `Opening
balance` adjustments instead of leaving the ledger the seed wrote.

**Routes** (all tenant-scoped):

| Route | Permission | Answers |
|---|---|---|
| `POST /stock-adjustments` `{variant_id, delta, note}` | `stock:adjust` | 201 `{data: {movement, level}}`. `delta` is a non-zero integer, at most 1,000,000 either way; `note` is required (1 to 500 characters after trimming); an unknown variant is 422 on `variant_id`; a result below zero is 422 on `delta` (`would make stock negative`), below reserved stock 422 on `delta` (`would go below reserved stock`). A `branch_id` in the body is an unknown field (400): the branch is the header's. It is not idempotent: a repeated call adjusts again. |
| `GET /stock-movements` | `stock:list` | Cursor mode only, newest id first; no `sort`, and a request with neither `cursor` nor `ids` is a 422 on `cursor`. Filters: `variant.id` (`eq`), `variant.sku` and `product.name` (`contains`), `reason` (`in`), `created_at` (`between`), `delta` (`gt`, `lt`). `ids` is supported. |
| `GET /stock-movements/{id}` | `stock:show` | One movement; another branch's is 404. |

A movement row is `{id, created_at, variant, product, delta, reason, order_id,
purchase_order_id, staff: {id, name} | null, note}`. There is no `PATCH`, `PUT`
or `DELETE`: those answer 405 from the router, and the append-only trigger
refuses a direct update or delete.

## Uploads (`internal/uploads`)

Images for products, stored on the local file system under `UPLOAD_DIR`
(`uploads.path` holds the bare stored name). Behind `(*auth.Handler).Authenticated`
like the other resources, and with no permission check yet (`TODO(#21, #22)`):
any signed-in staff member may upload and read any upload.

| Endpoint | Behaviour |
|---|---|
| `POST /uploads` | `multipart/form-data`, the first part named `file`. 201 `{data: {id, mime, size, url, created_at}}` with `url` = `/api/v1/uploads/<id>/content`. |
| `GET /uploads/{id}/content` | 200 with the bytes (`http.ServeContent`: range and conditional requests work). 404 for an id that is not a canonical uuid (checked before any SQL), an unknown id, and a row whose file is gone (logged at `error` without the path). |

- The type comes from `http.DetectContentType` on the first 512 bytes:
  `image/jpeg`, `image/png` or `image/webp`. The part's `Content-Type` and file
  name are ignored; SVG and GIF are refused. The image is not decoded.
- The stored name is `<upload id>.<jpg|png|webp>`, made by the server. The
  client's file name is never stored, logged or returned, and no route takes a
  path or a file name. The content route opens `UPLOAD_DIR/<row.path>` only
  after checking that `row.path` is a bare file name; a row that fails that is
  a 500.
- At most 5 MiB of content. The body is capped with `http.MaxBytesReader` at
  5 MiB + 64 KiB, and the handler streams the file to a temporary file in
  `UPLOAD_DIR`, counting bytes, so a larger body is refused without being read
  to the end. No transaction or pool connection is held while the body is read.
- Every refusal is 422 on `file`: `is required` (no `file` part, an empty file,
  a body that is not multipart, or a malformed multipart message; Go's parser
  also refuses a part whose header holds a NUL byte), `is too large`, or `must
  be a JPEG, PNG or WebP image`. Further `file` parts are ignored.
- Order: sniff and count while writing the temporary file, rename it to the
  final name, insert the row (`staff_id` from the session). When the insert
  fails the file is removed; the temporary file is removed on every failure.
- Headers of the content response: `Content-Type` from the row,
  `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src
  'none'; sandbox`, `Content-Disposition: inline` and `Cache-Control: private,
  max-age=31536000, immutable`, plus `Cross-Origin-Resource-Policy:
  same-origin`.
- Deadlines: the server-wide `ReadTimeout` (15 s) and `WriteTimeout` (30 s) are
  too short for a 5 MiB file over a slow link, so these two routes set their
  own through `http.ResponseController`: `POST /uploads` has 2 minutes to read
  the whole request, `GET /uploads/{id}/content` 2 minutes to write the file.
  A body still unfinished when the read deadline passes is 408 `request
  timeout`, with no file and no row left. The wrapper writers implement
  `Unwrap`, which is what lets the controller reach the connection.
- Durability: the temporary file is `fsync`ed before the rename, so a stored
  file is whole after a crash. `New` removes `.upload-*` files in `UPLOAD_DIR`
  older than one hour (a crash between creating the temporary file and the
  rename leaves one); a failure to do so is logged at `warn` and never stops
  start-up.
- Not in this issue: deleting uploads, cleaning up uploads that no product
  refers to (a product's image can be removed or replaced, and the old upload
  and its file stay), thumbnails or resizing, an upload rate limit, images on
  variants. A crash between the rename and the insert can leave a stored file
  with no row, and nothing removes it.

## Database timeout

`database.Open` sets `statement_timeout` to 15 seconds on every connection, so
an expensive filter cannot hold a connection indefinitely. The cancelled
statement (SQLSTATE `57014`) is answered 503 `server busy` with `Retry-After:
5`, and logged at warn level, also when a handler wrapped it in
`httpx.Internal`.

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
| `57014` statement timeout | 503 `server busy` with `Retry-After: 5`, and a warn log |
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

`httpx.DecodeJSON` (`DecodeJSONLimit` for a larger limit) requires `Content-Type: application/json` (415), limits the
body to 1 MiB (413), and rejects `null`, unknown fields, wrong types, empty
bodies and trailing data (400) without echoing the input. `httpx.NewValidator`
collects field messages (`Add`, `Check`, `Required`) and `Err()` returns the
422.

`httpx.UpdateOutcome(rows, exists)` turns the row count of a versioned UPDATE
into nil, 409 (stale version) or 404; more than one row, or a negative count,
is a 500. `PATCH /suppliers/{id}` is the first update endpoint, and its tests
prove the "stale version returns 409" rule end to end.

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

`GET /api/v1/suppliers` is the first list endpoint (page and `ids` modes).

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

`Select` and `Count` number the placeholders after `base.Args`. The single
clauses (where, order by, limit) are not exported: a list can only be built
through `Select`, `Count`, `SelectScoped` and `CountScoped`, so a tenant-scoped
list cannot be built without its branch predicate.
`columns` and `from` are trusted text from the handler, never from the request.

Responses: `httpx.WriteList(w, data, total)` writes `{"data":[...],"total":n}`,
`httpx.WriteCursorList(w, data, next)` writes `{"data":[...],"next_cursor":...}`
(`null` when `next` is empty) and `httpx.WriteMany(w, data)` writes
`{"data":[...]}`. An empty or nil slice is `[]`, never `null`.
