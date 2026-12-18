# admin

The Backroom admin single-page app: Vite, React, TypeScript, Refine and Ant
Design. The Ant Design layout (sider, header with the user menu, title
"Backroom") around a blank dashboard, behind sign-in. See [docs/spec.md](../../docs/spec.md):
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

- Data provider (issue #13), permissions and branch switching (#20 to #22),
  invitations (#24).
- i18n (copy is English for now).
- Resources other than the dashboard.

## No third-party requests

Refine sends usage telemetry to `telemetry.refine.dev` unless it is switched
off. `App.tsx` sets `options.disableTelemetry: true`; a test fails if the app
makes any request on mount. There are no external fonts, scripts or analytics.

## Layout notes

`src/layout.tsx` holds the `Header` (a `<header>` bar with the user menu on
the right) and a `Sider` wrapper around Refine's `ThemedSider`.
At phone and tablet widths `ThemedSider` draws its menu button with
`position: fixed; top: 64px`, which covers the page content. `src/styles.css`
moves that button into the header (`.backroom-sider > .ant-btn`: `top: 12px`)
and, on a phone, 12 px in from the screen edge (`left: 12px`). Revisit it
when `@refinedev/antd` is upgraded.

## Known warnings

- Dev only: `Warning: [antd: Menu] children is deprecated. Please use items
instead.` comes from `ThemedSider` in `@refinedev/antd` 6.0.3, which renders
  `Menu.Item` children. This app does not use `Menu` itself.

## Bundle size

`pnpm build` produces one JavaScript chunk of 1,090 kB (348 kB gzip). It is not
optimised yet; Vite warns about it.

## API types

`src/api/schema.d.ts` is generated from `apps/api/openapi.yaml` with
`openapi-typescript` 7.13.0 (`make admin-generate`, or `pnpm gen:api`). It is
committed, never edited by hand, and excluded from Prettier and ESLint.
`src/api/index.ts` re-exports it with a few aliases; every type that describes
the API is imported from there and none is declared by hand.

`make admin-check` (and CI) runs `pnpm gen:api:check` first, which fails when
the document changed and the types were not regenerated.
