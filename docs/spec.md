# Backroom — multi-branch retail back office (Go API + Refine)

> สรุป: แอปหลังบ้านร้านค้าหลายสาขา (สินค้า, stock, ใบสั่งซื้อ, order, พนักงาน, สิทธิ์)
> เลือกโดเมนนี้เพราะบังคับให้ใช้ทุก provider และ hook ของ Refine และมีเงิน/stock
> ซึ่งเป็นจุดที่ Go API ต้องถือกฎเอง ฝั่ง client (ลูกค้า) อยู่นอก spec นี้

Status: draft v0.1. Scope: admin SPA and the Go admin API. The customer-facing
client and its public API are out of scope and get their own spec.

## 1. Goal

Build one reference back office that exercises every Refine provider and every
commonly used Refine hook against a Go REST API, so that the API conventions,
the Refine data provider, and the shared UI pieces can be lifted into future
projects unchanged.

Success is measured by the coverage matrix in section 8: every row has a
working screen and an end-to-end test.

## 2. Why this domain

| Need | What in the domain forces it |
|---|---|
| Multi-tenancy | Branches: every stock and order row belongs to one branch |
| Relations, nested forms | Products with variants, orders with lines |
| Tree data | Category hierarchy |
| Wizard form | Purchase order: supplier, lines, review |
| State machine, custom actions | Order and purchase-order status transitions |
| Append-only data | Stock movement ledger (no update, no delete) |
| Realtime | New and changed orders appear without reload |
| Bulk operations | Bulk price change, bulk archive, CSV import of products |
| Field- and row-level permissions | Cost price hidden from cashiers; staff see only their branches |
| Audit trail | Who changed a price, who cancelled an order |
| File upload | Product images |
| Aggregates | Dashboard: sales, low stock, pending purchase orders |

## 3. Architecture

```
Refine SPA (React, Vite)  --HTTPS, cookie session-->  Go admin API  -->  PostgreSQL
                          <--SSE (live events)------
```

- The Go API is the only writer to the database and owns all migrations.
- The SPA holds no business rule. Every permission and every invariant is
  enforced by the API; the SPA only hides what the API would refuse.
- Invariants live in the database where possible (`CHECK`, `UNIQUE`, foreign
  keys, `NOT NULL`), so a later second service cannot bypass them.

### Default stack (adjust before build; versions not yet checked)

- Go: standard `net/http` router, `pgx` driver, `sqlc` for typed queries,
  `goose` for migrations.
- PostgreSQL 18 or later (built-in `uuidv7()`, used by seeds and ad-hoc SQL;
  the API generates its own ids).
- Contract: one OpenAPI document checked into the repo; TypeScript types for
  the SPA are generated from it.
- SPA: `@refinedev/core` with the Ant Design integration (`@refinedev/antd`).
  Tables, forms, modal, drawer and steps forms use its hooks and components;
  no second UI kit is added.

## 4. Domain model

All tables: `id`, `created_at`, `updated_at`, `version` (integer, starts at 1,
incremented on every update by the API's own `UPDATE`, not by a trigger).
Exceptions: the append-only ledgers `stock_movements` and `audit_logs` carry
only `id` and `created_at`, and `document_counters` has a composite key.
Money is integer satang.

Ids: every primary key and foreign key is a UUIDv7 stored in a column of type
`uuid` (never `text`). The Go API generates the id before insert, so it is
known without `RETURNING` and can double as an idempotency key. There is no
second internal id. Because a UUID cannot be read out over the phone, `orders`
and `purchase_orders` also carry a human-readable number (below).

| Resource | Key fields | Notes |
|---|---|---|
| `branches` | name, code (unique), is_active | The tenant |
| `staff` | email (unique), name, password_hash, is_active, locale | Admin users |
| `roles` | name (unique, ignoring case), permissions (list of `resource:action`) | |
| `staff_branches` | staff_id, branch_id, role_id | Role is per branch |
| `invitations` | email (lower case), name, branch_id, role_id, invited_by, token_hash, expires_at, accepted_at, revoked_at, accepted_staff_id | An invitation is not a staff row: the person becomes one only by accepting it. One open invitation per address. Only the SHA-256 of the token is stored. Its status is derived: accepted, revoked, expired (`expires_at` has passed) or pending |
| `categories` | name, parent_id (nullable), position | Tree, max depth 4 (a root is depth 1). `position` is the 0-based index among siblings, kept contiguous by the API |
| `products` | sku (unique), name, category_id, status (draft, active, archived), price, cost_price, image_upload_id | Global across branches |
| `product_variants` | product_id, sku (unique), name, price_delta | Edited inside the product form |
| `suppliers` | name, phone, email | |
| `stock_levels` | branch_id, variant_id, on_hand, reserved | Cached balance; `CHECK (on_hand >= 0)` and `CHECK (reserved <= on_hand)` |
| `stock_movements` | branch_id, variant_id, delta, reason (purchase, sale, return, adjustment, transfer), order_id, purchase_order_id, staff_id, note | Append-only ledger (a database trigger rejects update and delete). `purchase` rows carry `purchase_order_id`, `sale` and `return` rows carry `order_id`, `adjustment` and `transfer` carry neither. Sign: `purchase` and `return` positive, `sale` negative, `adjustment` and `transfer` either. A cancel or refund writes `return` rows |
| `purchase_orders` | po_number (unique), branch_id, supplier_id, status (draft, ordered, received, cancelled), total | `po_number` like `PO-BKK-2612-00042` |
| `purchase_order_lines` | purchase_order_id, variant_id, qty, unit_cost | One line per variant per order |
| `customers` | name, phone, email | Read-mostly from admin |
| `orders` | order_number (unique), branch_id, customer_id (optional), status (pending, paid, packed, shipped, completed, cancelled, refunded), total | `order_number` like `BKK-2612-00042`: branch code, year-month, per-branch monthly counter allocated under a row lock |
| `order_lines` | order_id, variant_id, qty, unit_price, name_snapshot | Price and name are snapshots; one line per variant per order |
| `uploads` | path, mime, size, staff_id | |
| `document_counters` | branch_id, kind (order, purchase_order), period (YYMM), last_value | The row the API locks to allocate `order_number` and `po_number` |
| `audit_logs` | staff_id, branch_id, resource, action, record_id, data, previous_data, name | Written by the API only |

### Rules the API owns

1. `stock_levels.on_hand` equals the sum of `stock_movements.delta` for that
   branch and variant. A database trigger on `stock_movements` moves the level
   when a movement is inserted, and the database refuses any other statement
   that sets `on_hand` or changes a level's `branch_id` or `variant_id`, so a
   level's `on_hand` and key cannot be written except by a movement. The API
   writes movements only through one ledger writer, in one transaction, level
   rows locked first (`SELECT ... FOR UPDATE`), always in ascending
   `variant_id` order, and refuses a movement that would leave a level below
   zero or below its reserved stock before writing anything.
2. `stock_movements` has no update and no delete endpoint. A mistake is fixed
   by a compensating movement.
3. Status changes go only through the transition endpoint (5.7). A plain
   `PATCH` that includes `status` is rejected with 422.
4. Receiving a purchase order creates one `purchase` movement per line, once.
   Receiving twice returns 409.
5. Cancelling or refunding an order returns stock exactly once.
6. An update whose `version` does not match the stored row returns 409.
7. Document numbers are allocated with a single upsert on `document_counters`
   (`insert ... on conflict (branch_id, kind, period) do update set last_value =
   document_counters.last_value + 1 returning last_value`), never
   select-then-insert.
8. Lock order, project-wide: the document counter first, then stock levels in
   ascending `variant_id`. A missing stock level row is created with
   `insert ... on conflict do nothing` before locking.
9. An order or purchase order that has stock movements cannot be deleted; the
   database refuses.
10. In production the application's database role must not own the tables and
    must not hold `TRUNCATE` or `TRIGGER`, because the append-only triggers
    cover neither of them, and `TRIGGER` lets a role disable them.
11. The category tree is at most 4 levels deep and has no cycle. Every create,
    move and delete of a category runs in one transaction that first takes one
    advisory lock, so two structural changes never interleave; the lock is
    taken before any row lock on `categories`, and nothing else is locked.
    A move renumbers the old and the new sibling list from 0.

## 5. API conventions

Base path `/api/v1`. JSON only. These conventions are the reusable part: the
Refine data provider is written once against them.

### 5.1 Mapping to the Refine data provider

| Provider method | Request | Response body |
|---|---|---|
| `getList` | `GET /{resource}?page&per_page&sort&filters` | `{ "data": [...], "total": n }` |
| `getOne` | `GET /{resource}/{id}` | `{ "data": {...} }` |
| `getMany` | `GET /{resource}?ids=<uuid>,<uuid>` (max 100) | `{ "data": [...] }` |
| `create` | `POST /{resource}` | `{ "data": {...} }`, 201 |
| `update` | `PATCH /{resource}/{id}` | `{ "data": {...} }` |
| `deleteOne` | `DELETE /{resource}/{id}` | `{ "data": {...} }` |
| `createMany` | `POST /{resource}/bulk` with `{ "items": [...] }` | `{ "data": [...] }` |
| `updateMany` | `PATCH /{resource}/bulk` with `{ "ids": [...], "variables": {...} }` | `{ "data": [...] }` |
| `deleteMany` | `DELETE /{resource}/bulk` with `{ "ids": [...] }` | `{ "data": [...] }` |
| `custom` | any path under `/api/v1` | endpoint-specific |
| `getApiUrl` | returns the base path | |

Bulk endpoints are all-or-nothing: one transaction, at most 500 items. They
exist for products only so far; another resource gets them when a screen needs
them. Errors are keyed by position (`items.<i>.<field>`, `ids.<i>`), and
`updateMany` sends no `version`: each updated record's `version` moves on, so
an open edit form meets a conflict on its next save.

### 5.2 Pagination and sorting

- `page` (from 1), `per_page` (default 20, max 100). `per_page=0` is not
  allowed; a select that needs everything pages through.
- `sort=-created_at,name`: comma-separated, `-` prefix for descending.
- A second list mode for infinite scroll: `?cursor=<opaque>&per_page=` returns
  `{ "data": [...], "next_cursor": "..." | null }`. Used by `stock_movements`
  and `audit_logs`, which grow without bound.

### 5.3 Filters

`filters` is the URL-encoded JSON of Refine's `CrudFilters` array, passed
through unchanged, so every operator and nested `or`/`and` group survives:

```json
[
  { "field": "status", "operator": "in", "value": ["draft", "active"] },
  { "operator": "or", "value": [
    { "field": "name", "operator": "contains", "value": "shirt" },
    { "field": "sku", "operator": "startswith", "value": "TS-" }
  ]}
]
```

- Each resource declares an allowlist of `field -> operators`. Anything
  outside it returns 422; a field name never reaches SQL as text.
- Operators to implement: `eq ne lt gt lte gte in nin contains ncontains
  startswith endswith between nbetween null nnull or and`. The case-sensitive
  variants (`eqs`, `containss`, and so on) are accepted where the plain one is.
- Group nesting depth is capped at 3, total conditions at 20.
- Relation fields use a dotted name from the allowlist, for example
  `category.id`.

### 5.4 Errors

One shape, matching Refine's `HttpError`, so server validation lands on the
form fields without glue code:

```json
{ "statusCode": 422, "message": "Validation failed",
  "errors": { "sku": ["SKU already exists"], "price": ["Must be 0 or more"] } }
```

| Status | Meaning | SPA behaviour |
|---|---|---|
| 401 | No or expired session | `authProvider.onError` logs out, redirects to login |
| 403 | Authenticated, not allowed | Notification; no logout |
| 404 | Missing or in another tenant | Refine error component |
| 409 | Version conflict or illegal transition | Notification with a reload action |
| 422 | Validation | Field errors |

### 5.5 Authentication

Opaque server-side session in an `HttpOnly`, `Secure`, `SameSite=Lax` cookie;
sessions stored in PostgreSQL so they can be revoked. Unsafe methods require
an `X-CSRF-Token` header whose value is returned by `GET /auth/me`.

| Refine method | Endpoint |
|---|---|
| `login` | `POST /auth/login` |
| `logout` | `POST /auth/logout` |
| `check`, `getIdentity` | `GET /auth/me` |
| `getPermissions` | `GET /auth/permissions` (for the active tenant) |
| `register` | `POST /auth/invitations/lookup` and `POST /auth/invitations/accept` (invite-only; no open sign-up; the token is in the JSON body, because the access log records paths) |
| `forgotPassword` | `POST /auth/password/forgot` (always 204) |
| `updatePassword` | `POST /auth/password/reset` (token) and `POST /auth/password` (signed in) |
| `updateIdentity` | `PATCH /auth/me` (name, locale, avatar) |

Login is rate-limited per account and per address: 5 failures lock the
account's login for 15 minutes, 20 failures lock the address (the same
numbers throttle `forgot`), and a locked key answers 429 with `Retry-After`.

Every unsafe request (`POST`, `PUT`, `PATCH`, `DELETE`), authenticated or not,
is also checked for origin: when an `Origin` header is present it must be the
request's own origin or listed in `ALLOWED_ORIGINS`, otherwise 403. A missing
`Origin` is allowed. There is no CORS: the admin SPA is served from the same
origin as the API (a dev proxy locally, a reverse proxy in production).

An invitation (`POST /invitations`, `staff:create` in the branch it is for) mails a
link `<PUBLIC_URL>/accept-invitation?token=<token>`: 32 random bytes in base64url,
valid 7 days, single use, never returned by an authenticated endpoint and never
logged. `lookup` shows who is invited where and `accept` creates the staff row
and the assignment; an unknown, used, revoked or expired token is one 404, both
calls are throttled per address with the numbers of `forgot`, and the password
follows the reset policy and is hashed only after the token has been checked.
Accepting does not sign anybody in: the person goes to the login page. Sending
(create and resend) is limited to 20 an hour per inviter. This is the only way a
staff row is created over HTTP. The admin removes the token from the page address
as soon as it has read it, on the accept and the reset-password pages, and its
`index.html` sets `<meta name="referrer" content="strict-origin">`, so the token
is not left in the history and never travels in a `Referer` header. A closed
invitation does not pin its role (deleting the role clears `role_id`); an open
one does (deleting the role is 409).

Password reset and invitation mail goes through a `Mailer` interface. Real delivery is a later
issue; until then `MAILER=none` (default) logs that mail is not configured and
`MAILER=log` logs the reset or invitation link for development, and is refused in production.

### 5.6 Multi-tenancy

- The active branch is part of the SPA URL (`/b/{branchCode}/orders`) and is
  sent on every request as `X-Branch-Id`.
- The API checks the header against `staff_branches` on every request. A
  missing, empty, malformed or repeated header returns 400; a branch the staff
  member does not belong to, or one that does not exist or is inactive, returns
  the same 403, so existence is not revealed.
- Tenant-scoped resources (`stock_levels`, `stock_movements`,
  `purchase_orders`, `orders`) are always filtered by it. A record of another
  branch returns 404, not 403. `GET /stock-levels`, `GET /stock-levels/{id}`,
  `GET /stock-movements`, `GET /stock-movements/{id}` and `POST
  /stock-adjustments` are the first of them; orders and purchase orders follow.
- Global resources (`products`, `categories`, `suppliers`, `customers`,
  `uploads`, `roles`) ignore the header, for reads and writes. A permission on
  one is held when any of the staff member's assignments to an active branch
  grants it, so the branch on screen never changes what they may do to data
  that is the same in every branch. A tenant-scoped route needs the permission
  in the role held in the branch of the header.

### 5.7 Custom endpoints

| Endpoint | Used by |
|---|---|
| `POST /orders/{id}/transitions` with `{ "to": "packed", "version": 3 }` | `useCustomMutation` |
| `POST /purchase-orders/{id}/transitions` | `useCustomMutation` |
| `POST /stock-adjustments` with `{ variant_id, delta, note }` | `useCustomMutation` |
| `GET /stock-movements` (cursor list, newest first; filters `variant.id`, `variant.sku`, `product.name`, `reason`, `created_at`, `delta`) | movement history, infinite scroll |
| `GET /dashboard/summary?from&to` | `useCustom` |
| `GET /dashboard/sales-series?from&to&bucket=day` | `useCustom` |
| `POST /uploads` (multipart, JPEG, PNG or WebP only, 5 MB) | upload field |
| `GET /uploads/{id}/content` | product image, thumbnails |
| `GET /categories/tree` | tree view |
| `POST /categories/{id}/move` with `{ parent_id, position, version }` | drag and drop, `Move up` / `Move down`, `Move to…` (`useCustomMutation`) |

`POST /stock-adjustments` needs `stock:adjust` in the branch of `X-Branch-Id`
and writes one `adjustment` movement for that branch (a `branch_id` in the
body is refused). `delta` is a non-zero integer of at most 1,000,000 either
way, `note` is required (1 to 500 characters). It answers 201 `{ data: {
movement, level } }`. A result below zero, or below the reserved stock, is 422
on `delta`; an unknown `variant_id` is 422 on `variant_id`. It is not
idempotent. Movements are never edited or deleted: `PATCH` and `DELETE` on
`/stock-movements` answer 405.

### 5.8 Realtime

`GET /live?channels=resources/orders,resources/stock_levels` is a Server-Sent
Events stream, authenticated by the session cookie and scoped to the active
branch. Event data matches Refine's live event:

```json
{ "channel": "resources/orders", "type": "updated",
  "payload": { "ids": ["019400a2-7c3e-7b1a-9f2d-3a5e8c1b4d60"] },
  "date": "2026-12-17T08:00:00Z" }
```

Types: `created`, `updated`, `deleted`. Events carry ids only; the SPA
refetches through the normal endpoints, so permissions are never bypassed.
The API fans events out with PostgreSQL `LISTEN/NOTIFY`, emitted after commit.
`liveProvider.publish` is not implemented: clients never publish.

### 5.9 Audit log

The API writes the audit row in the same transaction as the change. The SPA's
`auditLogProvider.create` is a deliberate no-op, because a client-written
audit trail can be forged or skipped.

- `auditLogProvider.get` -> `GET /audit-logs?resource=&record_id=` (cursor list)
- `auditLogProvider.update` -> `PATCH /audit-logs/{id}` with `{ "name": "..." }`
  (labels an entry; `data` is immutable)

### 5.10 Access control

Permissions are strings `resource:action`, with actions `list show create edit
delete` plus named ones (`orders:refund`, `products:view_cost`,
`stock:adjust`). `accessControlProvider.can` answers from the cached result
of `GET /auth/permissions`, which also returns `global_permissions` (the
any-branch union, for global resources). The catalogue of every permission is
`GET /permissions`. Every API route checks its permission on the server, on
every request (403 `forbidden`). A role cannot gain a permission its editor
does not hold, and no change may leave nobody with both `roles:edit` and
`staff:edit`. Roles are managed with `GET/POST /roles`, `GET/PATCH/DELETE
/roles/{id}` and assigned per branch with `PUT/DELETE
/staff/{staffId}/branches/{branchId}` (`staff:edit` in that branch).
Nobody changes someone who holds more than they do: replacing or removing an
assignment needs the caller's role in that branch to hold everything the
target's current role there grants; deactivating or reactivating a staff member
(`PATCH /staff/{id}`, `is_active`) needs the caller's any-branch permissions to
hold everything the target holds; resending or revoking an invitation needs the
caller's role in its branch to hold everything its role grants. Each is a 422
`holds a permission you do not hold`. Nobody deactivates themselves. Nobody
adds or removes a permission they do not hold, either: a role update needs
every permission it adds or removes in the caller's any-branch union, and
deleting a role needs all of its permissions. Resending or revoking an
invitation also needs `staff:create` in its branch (403 otherwise). A
deactivation closes the open invitations the member sent. A
deactivation deletes the member's sessions and their open reset links in the
same transaction. Field-level rules are applied by the API too:
without `products:view_cost` (held in any active branch), `cost_price` is
absent (the key is not there, not `null` or `0`) from every response that
carries a product, cannot be filtered or sorted on (422, like an unknown
field), and a write whose body contains the key at all is refused with 422
`cost_price: ["is not allowed"]`, nothing written; with the key absent, create
stores 0 and update leaves the value. An export must apply the same rule.

The admin hides what the user may not use: a sider item needs `list` on its
resource, a page needs the action of its route, and a button, a menu item or a
field is absent (not disabled) without its action. The API stays the
authority: a 403 `forbidden` makes the SPA read its permissions again.

## 6. Screens

| Screen | Contents |
|---|---|
| Login, forgot password, reset password, accept invitation | Auth pages |
| Dashboard | Summary cards, sales chart, low-stock table, live order feed |
| Products | Table with saved filters in the URL, bulk actions, CSV import and export; create/edit page with nested variants and image upload; auto-save on edit |
| Categories | Tree with drag-and-drop reorder; create and edit in a modal |
| Suppliers | Table; create and edit in a drawer |
| Purchase orders | Table; three-step create wizard; show page with receive and cancel actions |
| Stock | Levels table per branch (`/b/{branch}/stock`: search, sort, pages) with an adjust action in a modal (pessimistic save, refusals shown in the modal) and a link to the history; movement history with infinite scroll (`/b/{branch}/stock/movements`, cursor) |
| Orders | Live table; show page with lines, timeline and transition buttons |
| Customers | Table and show page with order history (read-only) |
| Staff, Roles | Invite staff, assign branch and role; permission matrix editor |
| Audit log | Global list, and a history tab on each show page |
| Profile | Name, locale, password |
| Shell | Branch switcher (a select in the header; every screen but Profile is under `/b/{branch}/`, and old paths such as `/products` redirect to the default branch), menu, breadcrumb, command palette, language switcher, light and dark theme |

## 7. Out of scope

- Customer-facing client and its public API.
- Payments. Order status `paid` is set by a transition, with no gateway.
- Transfers between branches (the `transfer` reason is reserved).
- Reports beyond the dashboard, email delivery beyond password reset and
  invitation, mobile layout below 768 px.

## 8. Coverage matrix

Done means every row has a screen and an end-to-end test. Every Refine
feature named here was checked against the Refine documentation on 2026-12-17;
check again against the installed version when `apps/admin` is scaffolded.

| Refine feature | Where it is exercised |
|---|---|
| `getList`, server pagination, multi-column sort | Products table |
| Filter operators, `or`/`and` groups | Products search and filter panel: `contains`, `or`, `in`, `eq`, `gte`, `lte` and `between`. The full operator set is proven by the API and data-provider tests, not by one screen |
| `syncWithLocation` | Products, orders tables |
| `getOne`, `useShow` | Order show page |
| `getMany`, `useSelect` with server search | Category and supplier pickers |
| `create`, `update` with server validation errors | Product form (duplicate SKU) |
| `deleteOne` | Supplier delete |
| `createMany`, `useImport` | Product CSV import. `useImport` (`@refinedev/core`) parses the file in the browser and defaults to one batch of unlimited size, so it is always given `batchSize: 500`, the API's bulk limit |
| `updateMany` | Bulk price change, bulk archive |
| `deleteMany` | Bulk delete of draft products |
| `useExport` | Product export. `useExport` (`@refinedev/core`) pages through `getList` in the browser, 20 rows a request by default; it is given `pageSize: 100`, the API's maximum, and the active filters and sorters |
| `custom`, `useCustom` | Dashboard |
| `useCustomMutation` | Order transitions, stock adjustment |
| `useInfiniteList` | Stock movements, audit log |
| `mutationMode: pessimistic` | Orders, stock (anything with money or stock). The stock adjustment uses `useCustomMutation`, which has no mode option and touches no cache, so it is pessimistic by construction |
| `mutationMode: optimistic` | Category rename and reorder |
| `mutationMode: undoable` | Supplier delete, product archive |
| `autoSave` | Product edit |
| `warnWhenUnsavedChanges` | Product and purchase-order forms |
| `useModalForm` | Categories |
| `useDrawerForm` | Suppliers |
| `useStepsForm` | Purchase-order wizard (`@refinedev/antd`; returns `current`, `gotoStep`, `stepsProps`, `formProps`, `saveButtonProps`, `submit`) |
| `useInvalidate` | After a transition: order, stock levels, dashboard |
| Optimistic concurrency (409) | Two tabs editing one product |
| `authProvider`: all ten methods | Auth pages, profile |
| `accessControlProvider`, `CanAccess`, button-level checks | Cashier vs manager; hidden cost price |
| Multi-tenancy | Branch switcher, tenant in route (`/b/{branch}/…`), `X-Branch-Id` on every request, cache emptied on switch; the Stock levels table is the first tenant-scoped screen |
| `liveProvider`, `liveMode: auto` | Orders table, dashboard feed |
| `liveMode: manual` | Order show page: "this order changed, reload" |
| `auditLogProvider` | History tab, audit log page |
| `i18nProvider` | Thai and English, including server error messages |
| `notificationProvider` | Success, error, undo countdown |
| Router integration, nested resources | `/b/{branch}/products/{id}/variants` |
| Menu, breadcrumb, document title | Shell |
| Command palette | Shell (`@refinedev/kbar`: `RefineKbarProvider` around `Refine`, `RefineKbar` inside it) |
| Multiple data providers | `default`, plus a second one for `/audit-logs` cursor lists |
| Resource `meta` | Passing tenant and cursor mode to the provider |

## 9. Tests

- Go: every rule in section 4 has a test. The stock rules run concurrently
  (parallel receive, parallel cancel) and must hold on three consecutive runs.
- Go: filter parser is tested per operator, plus rejection of unlisted fields,
  over-deep groups, and SQL metacharacters in values.
- Go: tenant isolation: every tenant-scoped endpoint is called with another
  branch's id and must return 404 or 403.
- End-to-end: one browser test per matrix row, each saving a screenshot.

## 10. Milestones

1. Contract: OpenAPI document, migrations, seed data, auth, the generic list
   endpoint with filters and sorting.
2. Refine data provider and auth provider; products, categories, suppliers.
3. Multi-tenancy, roles, access control, staff.
4. Stock ledger, purchase orders, orders, transitions.
5. Live events, audit log, dashboard.
6. Import and export, i18n, command palette, remaining matrix rows.
7. Extract: data provider, filter parser, and list/form helpers into reusable
   packages.

## 11. Open decisions

- D1. UI integration: decided, Ant Design. Rejected: headless core with
  shadcn/ui (more control, but every table and form component written by hand).
- D2. Ids: decided, UUIDv7 as the only id. Rejected: bigint (guessable, leaks
  row counts to the future client API); bigint primary key plus a public
  `uuid` column (narrower foreign keys, but a second index per table, an id
  translation on every request and join-based relation filters, which is not
  worth it below hundreds of millions of rows).
- D3. Sessions: PostgreSQL (assumed) or Redis.
- D4. SSE (assumed) or WebSocket for live events.
- D5. Whether products are global (assumed) or per branch.
