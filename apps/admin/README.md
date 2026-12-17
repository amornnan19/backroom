# admin

The Backroom admin single-page app: Vite, React, TypeScript, Refine and Ant
Design. It is an empty shell: the Ant Design layout (sider, header, title
"Backroom") around a blank dashboard. See [docs/spec.md](../../docs/spec.md):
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

## Deliberately missing

- Data provider and auth provider (the API client and the login page).
- i18n (copy is English for now).
- Resources other than the dashboard.

## No third-party requests

Refine sends usage telemetry to `telemetry.refine.dev` unless it is switched
off. `App.tsx` sets `options.disableTelemetry: true`; a test fails if the app
makes any request on mount. There are no external fonts, scripts or analytics.

## Layout notes

`src/layout.tsx` holds an empty `Header` (a `<header>` bar; no user menu until
authentication exists) and a `Sider` wrapper around Refine's `ThemedSider`.
At phone and tablet widths `ThemedSider` draws its menu button with
`position: fixed; top: 64px`, which covers the page content. `src/styles.css`
moves that button into the header (`.backroom-sider > .ant-btn`). Revisit it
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
