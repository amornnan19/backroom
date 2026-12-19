# admin

The Backroom admin single-page app: Vite, React, TypeScript, Refine and Ant
Design. The Ant Design layout (sider, header with the user menu, title
"Backroom") around a blank dashboard, behind sign-in; every screen but the profile is under
a branch in the URL (`/b/BKK/…`). See [docs/spec.md](../../docs/spec.md):
section 6 (screens) and section 8 (coverage matrix).

## Versions

Every dependency is pinned to an exact version in `package.json`.

| Package                   | Version | Note                                                      |
| ------------------------- | ------- | --------------------------------------------------------- |
| `@refinedev/core`         | 5.0.12  |                                                           |
| `@refinedev/antd`         | 6.0.3   | peer `antd ^5.23.0`                                       |
| `@refinedev/react-router` | 2.0.4   | peer `react-router ^7.0.2`                                |
| `antd`                    | 5.29.3  | not the latest major: `@refinedev/antd` 6 needs antd 5    |
| `react-router`            | 7.18.8  | not the latest major: `@refinedev/react-router` 2 needs 7 |
| `react`, `react-dom`      | 19.3.1  |                                                           |
| `vite`                    | 8.4.4   |                                                           |
| `vitest`                  | 5.1.2   |                                                           |
| `typescript`              | 6.0.3   | not 7: `typescript-eslint` 8.76 supports TypeScript <6.1  |

Node `>=22.12` and pnpm 12.26 (`packageManager`).

Also pinned: `@ant-design/v5-patch-for-react-19` 1.0.3, the official
compatibility package for running antd 5 on React 19 (imported first in
`src/App.tsx`).

## Commands

From the repository root:

- `make admin-install` installs from `pnpm-lock.yaml` (frozen).
- `make admin-dev` starts the dev server on http://127.0.0.1:5173.
- `make admin-check` runs the format check, lint, type check, tests and build.

Inside `apps/admin`, `pnpm dev`, `build`, `preview`, `typecheck`, `lint`,
`format`, `format:check` and `test` are the same scripts.

## Dev proxy

The dev server proxies `/api`, `/healthz` and `/readyz` to the API at
`http://127.0.0.1:8080`, so the browser talks to the API from the same origin.
The API has no CORS on purpose; do not add it, add a proxy entry instead.
`changeOrigin` stays off, see Authentication.

## Authentication

- `src/api/http.ts` is the only place that calls `fetch`. `src/api/auth.ts`
  wraps the `/api/v1/auth` endpoints with the generated types.
- `src/providers/auth-provider.ts` is Refine's `AuthProvider`. `login` posts the
  credentials, then calls `GET /me`; `check` is `GET /me` (concurrent calls share
  one request); a 401 signs out, any other failure does not.
- The session is an `HttpOnly` cookie set by the API; JavaScript never sees it.
  The CSRF token comes only from `GET /me` and is held in a module variable in
  `src/api/http.ts` (never in `localStorage`, `sessionStorage` or a cookie), so
  a page reload fetches it again. Unsafe requests send it as `X-CSRF-Token`.
- `src/guards.tsx` holds the two route guards, written on Refine's
  `useIsAuthenticated` instead of `<Authenticated>`: Refine invalidates the
  session check after every sign-in attempt, and `<Authenticated>` unmounts its
  children while the check runs, which emptied the login form. `RequireAuth`
  covers everything except `/login`, `/forgot-password` and `/reset-password`
  (signed out goes to `/login?to=<path>`; a check that fails without a 401
  shows a "Cannot reach the server" result with Retry, not the login page).
  `RequireGuest` covers the three public pages and sends a signed-in user on.
  Only a plain same-origin path is followed in `to` (`readTo` in
  `src/providers/auth-provider.ts`); anything else is dropped from the URL.
- A 401 on any request ends the session and goes to
  `/login?reason=expired&to=<path>`, where the page says the session ended.
- The login, forgot-password and reset-password pages are written by hand
  (`src/pages/auth/`), not Refine's `AuthPage`: they keep the form and the
  failure on the page, show a failure inline and not as a toast, and use
  `autocomplete` values a password manager understands. `/profile` is written
  by hand too. There is one way to sign out, the header menu; the sider's own
  `Logout` item is removed.
- The API refuses a request whose `Origin` is not its own `scheme://host`, so
  the Vite proxy must pass the browser's `Host` header through. Do not set
  `changeOrigin: true`; a 403 `cross-origin request refused` means it is on.
  In production the reverse proxy must likewise pass the original `Host` header
  to the API, or the API must be configured with `TRUST_PROXY` and
  `ALLOWED_ORIGINS`.

To try it:

1. `make db-up && make migrate && make seed`
2. `make run` (in a second terminal; add `COOKIE_SECURE=false MAILER=log` over
   plain HTTP: the reset link is then written to the API's log)
3. `make admin-dev`, open http://127.0.0.1:5173 and sign in as
   `owner@backroom.test` with the development password in
   [apps/api/README.md](../api/README.md).

## Deliberately missing

- Permissions in the UI (#22, #23), invitations (#24).
- i18n (copy is English for now).
- Resources other than suppliers, categories, products, stock levels and the
  stock movements.

## Branches (the URL, the gate, the header)

Every signed-in screen except `/profile` lives under `/b/:branch/…`
(`/b/BKK/products`); `:branch` is the branch **code**, never the id. The
pieces are in `src/branch.tsx`, `src/layout.tsx` and `src/api/http.ts`.

- **Routes.** `App.tsx` nests the pages under one `<Route path="/b/:branch"
element={<BranchGate />}>`, and the Refine resources use the same patterns
  (`list: "/b/:branch/products"`). `/`, `/products`, `/products/new`,
  `/products/:id/edit`, `/categories` and `/suppliers` still work: they replace
  themselves with the same path under the default branch, query kept
  (`LegacyRedirect`). The default branch is the code kept in `localStorage`
  under `backroom.branch` if the user still has it, otherwise the first of
  their branches by code; the key is written each time a branch page is shown
  (a code is not a secret). A deep link wins over what is stored.
- **How Refine fills `:branch`** (`@refinedev/core` 5.0.12,
  `@refinedev/react-router` 2.0.4). `composeRoute`, which `useGetToPath`,
  `useNavigation`, `useGo`, `useMenu` and the breadcrumbs all use, fills a
  route parameter from, in this order of priority: `meta` passed to the call,
  the current route's parameters (`useParsed().params`, which is
  react-router's `useParams()`, or `matchPath` against the matched resource
  route when that is empty), and the resource's own `meta`. So inside a
  branch page every Refine-built link and every `syncWithLocation` update
  already carries the current branch, and anything built outside a branch
  page has to pass `meta: { branch }`. One thing does not follow that rule:
  `ThemedSider` links each item to the resource's route as written
  (`/b/:branch/products`), not to the composed one, so `Sider` in
  `src/layout.tsx` draws the items itself from `useMenu`. Items with an
  unfilled parameter are hidden (`hideOnMissingParameter`), which is why the
  sider shows nothing until the user's branches are known. Our own links and
  `navigate` calls use `useBranchPath()`.
- **`BranchGate`** resolves the code against `me.branches` (case ignored: a
  different casing is replaced by the canonical code, query kept) and renders,
  inside the shell and without redirecting, `You do not have access to this
branch.` with links to the same sub-path in the user's own branches when the
  code is not theirs (nothing is sent for it), or `Your account is not assigned
to a branch.` when they have none (on every `/b/…` path and on `/`; Profile
  and sign-out still work). For a branch of the user's it calls
  `setActiveBranch(id)` **during render**, before its children render: a
  child's query starts in its own effect, which runs before the gate's, and
  must already carry the id. `OutsideBranch` (around `/profile`) and
  `resetSession` clear it.
- **`X-Branch-Id`.** `src/api/http.ts` sends the active branch's id on every
  request while one is set (the API ignores it on global routes). A request
  remembers the id it was sent with; if another branch is active (or none) when
  the answer arrives, it rejects with an `AbortError`, the error an aborted
  request already gives, so the data is dropped with no notification and no
  error state.
- **Switching.** The header has a branch `Select` (`aria-label="Branch"`; the
  code alone, 40 px tall, on a phone) left of the user menu, or a plain label
  for a user with one branch. Choosing a branch goes to the **list page of the
  current resource** in the new branch (`/b/BKK/products/123/edit` becomes
  `/b/CNX/products`; no query, no record id) through `navigate`, so a page with
  unsaved changes asks through its leave guard first and the select, which the
  URL controls, shows the old branch again if the user stays. The gate empties
  the cache when the resolved branch is not the one the cache holds
  (`adoptCache`: switcher, back and forward, and a return from the profile),
  in the render, before the pages: it cancels in-flight `["data", …]` queries
  and removes them (the same function as at the end of a session). The pages
  are keyed by branch id, so they mount afresh; Refine keys data by resource,
  not by branch, and a page that stayed mounted would keep its rows while the
  new ones load (`keepPreviousData`).
- **A removed assignment.** A 403 with `no access to this branch` from any
  Refine request makes `authProvider.onError` read `/auth/me` again, once per
  page view (`allowBranchRecheck` re-arms it when a branch page is shown); the
  gate then shows the no-access page. A second such answer only shows the
  page's own inline error.
- In tests the fake API gives the user two branches (`bkk`, `cnx`; set
  `api.state.branches` for another set), serves `/stock-levels` with the
  header check of the real API, and `api.hold(key, when)` can hold the calls of
  one branch only.

## Stock (the first branch-scoped screen)

One sider item, two views, switched by a `Segmented` control under the
heading (`header.tsx`; it changes the path, so the URL is the state). Both
show `Stock` with `Branch: <code> — <name>` under it and need `stock:list`.

**Levels** (`/b/:branch/stock`, `list.tsx`, resource `stock-levels`) follows
the suppliers list: a search box (`or` over `variant.sku`, `variant.name` and
`product.name`, in the URL like the products list's), a table from 576 px up
(`SKU`, `Variant`, `Product`, `On hand`, `Reserved`, `Available`, `Updated`,
`Actions`; `SKU`, `On hand` and `Updated` sort; numbers are right-aligned with
`tabular-nums`) and cards below it with a `Sort by` select, `<n> items`, the
empty state and the no-results state with `Clear search`, and the last rows
kept with the error above them when a reload fails. Each row has `Adjust`
(only with `stock:adjust`) and `History` (a link to the movements of that
variant); on a phone both are 40 px buttons.

- **Adjust** (`adjust-modal.tsx`) is a modal with `Add` / `Remove`, a whole
  `Quantity`, a live `New on hand` line and a required `Reason` (the API's
  `note`, 500 characters). It is saved with `useCustomMutation` on `POST
/stock-adjustments` (`{ variant_id, delta, note }`, `delta` signed): that
  hook touches no cache, so the save is pessimistic. Nothing on the list
  changes until the answer; then the levels are read again, the modal closes,
  `Stock adjusted.` is shown and focus goes back to the row's `Adjust`. While
  it is pending every control is off and the modal cannot be closed. The
  button is disabled when the result would be negative, with the reason in a
  second line inside it.
- A refusal stays in the modal with the input kept: the 422 on `delta` is
  worded under `Quantity` (for `would make stock negative` the list is read
  again first, so the sentence and the modal's `On hand` line carry the
  server's number even when the page was stale); a 422 on `note` is under
  `Reason`; a missing variant, a 403, 409, 429, 503 and no answer are alerts.
- The route is a kept route (`RequirePermission` with `keep`), so a
  permissions re-read after a 403 cannot unmount an open modal.

**Movements** (`/b/:branch/stock/movements`, `movements.tsx`, resource
`stock-movements`, hidden from the sider) is the ledger, newest first, as an
infinite list: `useInfiniteList` with `dataProviderName: "cursor"` (the
`cursor` entry of the data providers in `App.tsx`,
`createCursorDataProvider`), 20 rows a page. An `IntersectionObserver` on a
sentinel after the last row (200 px before it is in view) loads the next page,
one request at a time; `Load more` does the same for keyboards and for
browsers without the observer. A failed page keeps the rows, with the error and
`Retry` under them, and the observer does not ask again by itself. The query
has `staleTime: Infinity` and `gcTime: 0`: nothing reshuffles on screen, and
opening the view again starts from the first page. Filters are in the URL:
`q` (SKU or product), `reason` (repeated) and `variant` (an id; shown as a
closable `Variant: <SKU>` tag). Below 576 px the rows are cards.

In tests `IntersectionObserver` is a stub in `movements.test.tsx` written from
the DOM specification, and the fake API serves `/stock-movements` (45 rows in
Bangkok, cursor `after:<id>`) and `/stock-adjustments` with the API's rules.

## Suppliers (the pattern for the next resources)

`/suppliers` (`src/pages/suppliers/`) is the first resource and the one to
copy.

- `list.tsx`: `useTable` from `@refinedev/antd` with `syncWithLocation` (sort,
  search and page are in the URL), 20 rows a page, and a search box that is the
  hook's own search form, submitted 300 ms after typing stops. A failed load is
  an inline `Alert` with Retry above the rows that last loaded
  (`errorNotification: false`, `retry: false`; TanStack drops the data of a
  query key that fails, so the page keeps the last answer itself). A page past
  the end (an old link, or the last row of the last page deleted) goes to the
  last page. With no supplier at all the search box (kept mounted, hidden: the
  hook fills it) and the table give way to one empty state with one `New
supplier` button.
- Below 576 px (`Grid.useBreakpoint`) the table becomes cards: name, `tel:` and
  `mailto:` links, `Updated`, and `Edit` / `Delete` buttons with text, 40 px
  tall. A `Sort by` select drives the same sorters as the table headers, and
  the pager is Ant Design's simple one. In tests `window.innerWidth` is the
  width (`src/test/setup.ts` answers `matchMedia` from it; 1440 by default).
- `form-drawer.tsx`: `useSupplierDrawer("create")` wraps `useDrawerForm`,
  which has one action per instance. The edit drawer is
  `EditSupplierDrawer`, mounted only while a supplier was chosen (an edit
  `useForm` without an id logs a warning) and unmounted when its closing
  animation ends. Save is `pessimistic`; an edit sends only the changed
  fields and `version`; a 409 shows an `Alert` at the top of the drawer
  (`Reload` refills the form and refreshes the list); closing a form with
  changes asks `Discard changes?` (the hook's own `window.confirm` is off) and
  a tab close or reload asks the browser's own question (`beforeunload`).
  Server field errors are shown as sentences on their fields
  (`disableServerSideValidation`); Ant Design validates only fields with
  `rules`, so the page clears a field's error when it changes and every
  field's before each submit. Name takes focus when the drawer opens, and
  Enter saves (not while an input method is composing).
- Delete is Refine's `undoable` mode with a 5-second window, shown **in the
  row**: the row stays where it is, dimmed, with `Deleting…` under the name
  and `Undo` in place of its buttons. Refine's own notification cannot be
  used: Ant Design pauses a notification while the pointer is on it, so
  `Undo` could still be clicked after Refine had sent the request, and the
  row came back although the server had deleted it. Passing `onCancel` makes
  Refine's countdown silent and hands over `cancelMutation`; the page drops it
  and the Undo button 500 ms before the window ends and shows a spinner until
  the request settles, so an undo cannot reach a request that has left.
  Refine's cache edit removes the row at once; the page keeps its own copy of
  a pending row and puts it back where it was (`withPending`). Several rows
  can wait at once. Leaving the page during the window does **not** cancel
  the deletion: Refine owns the timer, and the notification `Deleted “name”.`
  still appears.
- Mutations pass `invalidates: []` and refresh the list themselves on
  success. Refine refetches every active query after a sign-out, so a 401 that
  also invalidated the list would end in a second sign-out, which drops the
  `to` the first one carried. `authProvider.onError` ignores a 401 once the
  login page already says the session ended, for the same reason.
- **A session ending empties the query cache.** `App.tsx` creates the
  `QueryClient` (with the two defaults Refine would have added:
  `refetchOnWindowFocus: false` and `keepPreviousData`) and registers it with
  the auth provider, which removes every query under `["data"]` (Refine keys
  data queries `["data", <provider>, <resource>, <action>, ...]`) in `logout`,
  in `check` on a 401 and in `onError` on a 401. A query that held rows and
  then failed with 401 keeps its error, and Refine's `useList` reports it again
  from an effect when the page next mounts, which signed the user straight out
  after signing in; and the next user must not see the previous user's rows.
- The data provider passes the abort signal Refine puts in `meta.signal` to
  `fetch` (reads only), so a superseded query is cancelled, and it refuses an
  id of `.`, `..` or one holding `/` or `\` before sending anything.
- The edit drawer reads the record again (`gcTime: 0`), so its `version` is
  the server's, not the list's.
- Inline SVG icons are in `src/icons.tsx` (`@ant-design/icons` is not a
  dependency).
- In tests antd gives every dialog the id `test-id`, so a drawer is found by
  its title text, not by `getByRole("dialog", { name })`, which would match
  nothing and pass an absence check for the wrong reason.

## Categories (the tree screen)

`/categories` (`src/pages/categories/`) is the first screen that is not a
table.

- `index.tsx`: Ant Design `Tree` over `GET /categories/tree` (`useCustom`; the
  response is one nested array, not a list), every node expanded the first time
  it is seen, `blockNode`. A row is the name, `3 products` / `1 product` (nothing
  for 0; the total of the whole branch, summed in the client from the API's
  direct counts) and a `More` button (`Actions for <name>`) that opens
  `Add subcategory`, `Rename`, `Move up`, `Move down`, `Move to…` and
  `Delete`. A disabled item says why on a second line of the item (no tooltip: a touch user cannot hover). The empty state, the load
  failure (with `Retry`, last tree kept) and the 401 end of session follow
  suppliers.
- `tree.ts` holds the rules the API owns, repeated so that a move the API would
  refuse is refused without a request (a warning notification) and so that a
  move that will be accepted can be shown at once: depth, "under itself or a
  descendant", `moved` and `renamed` (the tree as the API will have it), and
  `dropTarget` (what an Ant Design `onDrop` means: onto an expanded node
  that has children is its first child, because rc-tree reports the gap under
  it that way and Ant Design draws the line at that slot; onto a leaf or a
  collapsed node is its last child; between nodes is a position among the
  siblings that stay). The page also gives `Tree` an `allowDrop` built from the
  same `refusal`, so no line is drawn where a drop would be refused.
- **Rename and every move are optimistic.** Refine's `optimistic` mode rewrites
  the caches of the `categories` resource, and the tree is not one of them
  (it is a custom query), so the page keeps an `overlay`: the tree as it will
  be, shown in place of the loaded one until the request has settled and the
  tree has been read again. On failure the overlay is dropped (back to the last
  server state), the tree is read again, and a notification says
  `Could not rename category` / `Could not move category` with the API's reason.
  One change at a time (`busy`): while one is in flight the menu items that
  would start another are disabled, `Save` and `Move` are loading and dragging
  is off, so a rollback is always back to what the server has. Create and
  delete are pessimistic.
- Moving, three ways, all `POST /categories/{id}/move` (`useCustomMutation`):
  drag and drop at 576 px and wider (`draggable` with a handle; below that
  dragging is off), `Move up` / `Move down`, and `Move to…` (a `TreeSelect` of
  parents; the category itself, what is under it and parents that would go past
  4 levels are disabled). A move to another parent goes last among its new
  siblings.
- `name-modal.tsx` is the one-field dialog for creating a category, creating a
  subcategory and renaming one: a plain `Modal` and `Form` with
  Refine's `useCreate` / `useUpdate`, not `useModalForm` (a rename must stay
  open while its optimistic request is on the way, to show a 422 on the field
  or the 409 alert with `Reload`). Delete asks with `modal.confirm`.
- Focus: the tree is a tab stop (arrow keys move through it); every action is
  in the `More` menu; focus returns to the row's `More` button when a dialog
  closes and to the moved row after a move.
- In tests jsdom never finishes a CSS animation, so `endMotion` in
  `categories.test.tsx` ends the ones running before a dialog or a menu is
  looked for, and the page's `Tree` is wrapped (`vi.mock("antd")`) so a test can
  hand `onDrop` the information Ant Design would.

## Products (the form, and the list with filters)

`/products`, `/products/new` and `/products/:id/edit` (`src/pages/products/`).
Money is integer satang everywhere; `src/money.ts` turns what is typed into
satang by reading the digits as text (`toSatang`, never a multiplication) and
formats satang as `฿1,290.00` (`formatBaht`) or as an input's text
(`formatAmount`).

- `list.tsx` follows suppliers (table from 576 px, cards below, the URL holds
  page, sort and filters, the last rows stay when a reload fails, a page past
  the end moves to the last one, an in-row `Undo` for a delete). It differs in
  three ways. **Delete is only offered on a draft**, the API refusing the rest
  (a 409 for a draft that has history, or for a product that stopped being a
  draft, has its own message). **Filters**: the search box is an `or` group of
  `name contains` and `sku contains` (`filters.ts` writes and reads the
  `CrudFilter`s; a value that comes back from the URL is text, so every value
  is read as either), and a `Filters` button opens `filter-panel.tsx` (status
  `in`, category `eq`, price `gte` / `lte` / `between`) in a `Popover`, or a
  bottom `Drawer` on a phone. Nothing is applied until `Apply`; the active
  filters are closable tags and `Filters (n)` counts the panel's, not the
  search. **Sort by up to three columns**: Ant Design reports the sorted
  columns in column order with the one just clicked last, which would turn
  "Price, then Name" into "Name, then Price", so `sorters.ts` (`mergeSorters`)
  keeps the order the user built them in. The order the page opens with (name)
  is not the user's: clicking another column replaces it. A fourth key is
  refused with a warning, and a line above the table names the order when
  there are several.
- **Bulk actions** (`bulk.tsx`, `price-modal.tsx`, wired in `list.tsx`): the
  table has Ant Design `rowSelection` with `preserveSelectedRowKeys`, a card
  has a checkbox with a 40 by 40 px hit area. The selection (id, name and
  status of each product, so a product on another page can be named) survives
  paging and sorting and is cleared when the search or the filters change, when
  an action succeeds and by `Clear selection`. The bulk bar (`role="region"`)
  offers `Change price` (a dialog: one price, or a percentage), `Archive` (asks
  first) and `Delete` (no question, an undo instead: every row stays, dimmed,
  and one `Undo` in the bar takes the whole delete back until half a second
  before the request leaves). With more than 500 selected the three buttons are
  disabled, because the data provider would split the list into several
  requests and lose all-or-nothing. A refusal (a 422 with `ids.<i>`) is shown
  as `Nothing was <done>.` and one line per product, named from the selection;
  nothing is applied. A single-row delete and a bulk delete cannot be pending
  together. `updateMany` sends no version, so an edit page opened before a bulk
  change meets a 409 on its next save.
- The form is `fields.tsx` inside a `Form` that the create and the edit page
  own. The values are text (`model.ts`: `FormValues`); `validate` repeats the
  API's rules with the screen's sentences and `toWire` reads the form the way
  the API holds it (trimmed, upper-cased SKUs, satang). The messages under the
  fields are drawn from `validate` and from what the API said (`use-product-form.ts`),
  not from Ant Design's `rules`: a message from the API is kept only while its
  field still holds what was sent, and a submit clears them all. A new row of
  `Form.List` has a `key` of its own, so an error for `variants.1.sku` lands on
  the row that was sent second even if the rows were reordered since.
- **Auto-save (`edit.tsx`) is not Refine's `useForm({ autoSave })`**: that is a
  debounced `update` of the values it is given, with no limit of one request
  in flight, no way to flush it, no look at whether the form is valid, and the
  caller works out what changed and the `version`. The page does it on
  `useUpdate`: 1.5 s after the last change, when the form is valid and
  differs from the last saved product, it sends only what differs plus
  `version` (the whole `variants` array, with ids, if any variant differs),
  and takes the response as the new baseline. One save is in flight at a time;
  a change that arrives meanwhile is sent after it, once, with the new
  version. The same values that failed are not sent again by themselves:
  `Retry`, or the next change, does. A saved new row takes the id the API gave
  it (matched by SKU), or the next save would insert it again.
  A 409 `record was changed by someone else` stops auto-saving until `Reload`;
  a 409 `record is in use` (a variant with stock or orders) puts the removed
  rows back and carries on; a 404 stops auto-saving too.
- **Leaving**: `useLeaveGuard` sets Refine's `warnWhen` while the page has
  unsaved changes or a save in flight, which `UnsavedChangesNotifier` (in
  `App.tsx`) turns into a confirmation for in-app navigation and the browser's
  own question for a reload or a closed tab. The create page goes to the new
  product's page only once the guard is down.
- **The image** (`image-field.tsx`, first in Details) is an Ant Design
  `Upload` (`picture-card`, `maxCount` 1) whose `customRequest` calls
  `upload(path, file)` in `src/api/http.ts`: a `FormData` with one `file` part
  and the CSRF header, no `Content-Type` of its own (the browser writes the
  boundary), errors mapped like `request`'s; it is still the only caller of
  `fetch`. The form holds `image` (`{id, url}`); the wire value is
  `image_upload_id`, `null` to remove (a `PATCH` sends only the key that
  changed). A file of another type, or over 5 MB, is refused in the browser
  and nothing is sent; the API's 422 on `file` is worded the same way, any
  other failure is `The image could not be uploaded.`, and a network failure
  offers `Retry` for the same file. All of it is shown inline, under the field.
  While a file is on its way `Create product` is disabled (with its reason on a
  second line) and the edit page does not auto-save (`Uploading image…`).
  rc-upload makes its trigger a button (so Tab reaches it) only with
  `hasControlInside={false}`, and opens the file dialog on Enter only, so the
  field handles Space itself. A 401 from the upload drops the page's leave guard
  and then hands the error to Refine (`useOnError`), like a failed save. With
  an image shown there are two 40 px icon buttons beside it, `Replace image`
  (opens the same file dialog) and `Remove image`. A replacement keeps the old
  thumbnail, dimmed, under `Uploading…`, and the field's value changes only
  when the upload succeeds, so the edit page saves one `PATCH` with the new id
  and the old image is never cleared in between; if it fails or is refused the
  old image stays with the message under it. `Cancel` in the uploading tile
  aborts the request and leaves the value alone. After a success focus goes to
  `Replace image`; after a failure or a refusal (not a 401) it goes back to the
  control that started the upload, the card or `Replace image`. When the image
  file cannot be loaded the tile shows a placeholder and `Image not
available` (and the list a block like a product without an image), with
  Replace and Remove still there. A removed item stays in Ant Design's list while it animates out, up to 2 s where
  no animation event comes (jsdom): tests wait for it. The list shows the image
  as a 40 by 40 thumbnail before the name, a neutral block when there is none.
- In tests, the fake API (`src/test/fake-api.ts`) serves products with the
  API's validation messages, set semantics for variants, version checks and
  the 409s, and the three bulk routes with the same rules (keys by position,
  all-or-nothing). The caret of an upper-cased SKU is not testable in jsdom.

## No third-party requests

Refine sends usage telemetry to `telemetry.refine.dev` unless it is switched
off. `App.tsx` sets `options.disableTelemetry: true`; a test fails if the app
makes any request on mount. There are no external fonts, scripts or analytics.

## Layout notes

`src/layout.tsx` holds the `Header` (a `<header>` bar with the branch switcher
and the user menu on the right) and a `Sider` wrapper around Refine's
`ThemedSider`.
At phone and tablet widths `ThemedSider` draws its menu button with
`position: fixed; top: 64px`, which covers the page content. `src/styles.css`
moves that button into the header (`.backroom-sider > .ant-btn`: `top: 12px`)
and, on a phone, 12 px in from the screen edge (`left: 12px`). Revisit it
when `@refinedev/antd` is upgraded.

## Roles

`/b/:branch/roles`, `/roles/new` and `/roles/:id/edit` (`src/pages/roles`). The
editor reads the catalogue (`GET /permissions`) and the user's
`global_permissions` (`GET /auth/permissions`) afresh each time it opens. The
permission matrix is a real table (caption `Permissions`, a row a resource,
columns List to Delete, then `Other`), or a labelled group a resource below
576 px. A cell is **locked** (disabled, with `Locked` under it), checked or not,
when it is not in `global_permissions`: the API refuses to add a permission to
a role or take one from it unless its editor holds it, so the page does not
offer either. `All` toggles only the cells that are not locked. In the list, a
role that grants a permission the user does not hold shows `Locked` in place of
the trash control (a disabled `Delete` with the reason inside it on a phone),
because deleting a role removes all its permissions.

## Staff and invitations

`/b/:branch/staff` and `/staff/:id/edit` (`src/pages/staff`), Staff before Roles in
the sider. The list is the suppliers pattern (a table from 576 px, cards below;
search by name or email as an `or` group of `contains`, a `Status` select as
`is_active`, the last rows kept with an error above them when a reload fails),
with a second section, `Invitations`, below it (`staff:list`), whose own table
does not touch the address bar. `Invite staff` (`staff:create`) opens a modal;
field refusals are sentences under their fields, a 403 or a 429 is an alert in
the modal. `Resend` and `Revoke` are on pending and expired rows (`Revoke` asks
first). The edit page renames (versioned, with the conflict alert of the role
editor), has an `Active` switch (deactivating asks first, `Cancel` focused;
reactivating does not) and `Branches and roles`: one request per change, pending
on that row only, refusals inline on the row. On one's own page the switch and
every role is text with one line under it. Each assignment from the API says
whether the user may change it (`editable`, with a `reason`: `self`,
`not_in_branch`, `holds_more`); a row that is not editable shows its role as
text and the reason, with no `Remove`. The page is an Ant Design `Form`: the
person's name is the heading with the email under it, the email is text (`Email
cannot be changed.`), and the `Active` switch has its state under it (`Can sign
in.`). Below 576 px a line above the staff cards says how many invitations are
pending and takes the user to the section. A refused `Resend` or `Revoke` is a
sentence under its row or card. Buttons on these pages are at least 40 px tall
(`backroom-touch`; `Resend` and `Revoke` only on a phone). `Deactivate`,
`Remove` and `Revoke` share `confirm.tsx`.

`/accept-invitation?token=…` (`src/pages/auth/accept-invitation.tsx`) is outside
`RequireGuest`: a signed-in user sees `Sign out` instead (no silent switch of
account). It reads the token from the address into memory, then removes the
query from the address (`history.replaceState`, `useLinkToken`), looks it up
(`POST /auth/invitations/lookup`) and sends it in the body of `POST
/auth/invitations/accept`; the token is in no other request, address or store.
The reset-password page does the same. A reload therefore finds no token and
shows the "link is not valid" state. `index.html` sets `<meta name="referrer"
content="strict-origin">`, so the token, while it is in the address, never
leaves in a `Referer` header (the API's `Origin` check is unaffected).
Success goes to `/login?reason=invited`, which shows `Your account is ready.
Sign in.` Nobody is signed in by accepting.

## Access control

What the user may do is read from one `GET /auth/permissions` per branch
(`src/providers/access-control.ts`), cached in the query client under
`["permissions", <branch id>]`. `accessControlProvider.can` and the `useAccess`
hook (`src/access.tsx`) answer from it: a Refine resource maps to a permission
resource (`stock-levels` to `stock`), the dashboard's `list` is `dashboard:show`,
named actions (`view_cost`, `adjust`) pass through, an unknown resource or
action is `false`. Branch resources (`stock`, `dashboard`) read `permissions`,
global ones (products, categories, suppliers, uploads, roles, staff) read
`global_permissions`. Refine's own `useCan` cache is switched off
(`queryOptions: { staleTime: 0, gcTime: 0 }`), and `hideIfUnauthorized` is on.

- The permissions of the other branches are removed with the rest of the cache
  (`adoptCache` keeps only the branch being opened, `dropCachedData` all of
  them at sign-out), the key carries the branch and an answer whose
  `branch_id` is not the page's is never used. A 403 `forbidden` on any request
  reads them again once per page view (`recheckPermissions`, the same pattern
  as `recheckBranches`).
- While they load nothing protected shows: a page has a quiet placeholder, a
  control is absent, the sider is empty. A failure is an inline `Could not
load your permissions.` with `Retry`.
- `RequirePermission` (`src/guards.tsx`) wraps every resource route with the
  action it needs (`list`, `create` for `/new`, `edit` for `/:id/edit`); without
  it the page area shows `NoPermission` (the same copy everywhere, with a link
  to the first sider item the user may list, or "anything in this branch" when
  there is none). `Landing` sends `/b/<code>` to that item when the user may
  not open the dashboard.
- A control the user may not use is absent, not disabled: the `New ...`
  buttons, row Edit and Delete (products, suppliers, categories, roles), each
  item of the category row menu by its action (dragging needs `edit`), the
  product bulk bar (Change price and Archive need `edit`, Delete needs
  `delete`; with none the selection column and the bar are gone), the link on a
  product's name (`edit`), and the image field's upload and replace
  (`uploads:create`; without it the image is only shown).
- `cost_price`: without `products:view_cost` the product form has no Cost price
  field and no hint, the key is never sent (create, auto-save, bulk), and the
  missing value is not a change (`FormValues.cost_price` and `Wire.cost_price`
  are `undefined`). A 422 whose field message is `is not allowed` reads the
  permissions again like a 403 `forbidden`: the field goes, the save-time strip
  drops the key, the next submit or auto-save succeeds, and the form says once,
  where the field was, that the cost price was left out.
- Kept pages: a form route (`products` and `roles`, `/new` and `/:id/edit`)
  that was allowed when the user reached it stays mounted, with what was typed,
  until the user leaves its path, even when the permission goes meanwhile
  (`keep` on `RequirePermission`, which adds a warning above the page) or the
  branch stops being theirs (`BranchGate`). The page's own inline refusal is
  what shows for each further attempt. List routes follow the permissions.
  The tree is the same with and without the notice, or the page would mount
  again; `NoPermission` is for a path access was never granted for.

## Known warnings

- Dev only: `Warning: [antd: Menu] children is deprecated. Please use items
instead.` comes from `ThemedSider` in `@refinedev/antd` 6.0.3, which renders
  `Menu.Item` children. This app does not use `Menu` itself.

## Bundle size

`pnpm build` produces one JavaScript chunk of 1,619 kB (507 kB gzip). It is not
optimised yet; Vite warns about it.

## API types

`src/api/schema.d.ts` is generated from `apps/api/openapi.yaml` with
`openapi-typescript` 7.13.0 (`make admin-generate`, or `pnpm gen:api`). It is
committed, never edited by hand, and excluded from Prettier and ESLint.
`src/api/index.ts` re-exports it with a few aliases; every type that describes
the API is imported from there and none is declared by hand.

`make admin-check` (and CI) runs `pnpm gen:api:check` first, which fails when
the document changed and the types were not regenerated.
