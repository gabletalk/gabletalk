# Changing the code

A guide for developers who change or extend the server and the web client. For a rebrand you do not need
to change code: see [Your brand](branding.md).

## Set up

Requirements: Docker, Go 1.26 or later, Node.js 22.12 or later (see `.nvmrc`) and pnpm
(`corepack enable`).

```sh
pnpm install
make dev        # PostgreSQL in Docker + API server + web client on http://localhost:5173
```

The first `make dev` creates `owner@example.com` and prints a one-time password. `make dev-reset` deletes
the development database so the next `make dev` starts empty.

## Where things are

| Path | Contents |
|---|---|
| `server/cmd/app` | The `app` binary: `serve`, `migrate` and the operator commands. |
| `server/internal/api` | HTTP routes (`routes.go`), handlers, WebSocket, and their integration tests. |
| `server/internal/realtime` | WebSocket hub: who receives which event. |
| `server/internal/auth`, `audit`, `jobs`, `mailer`, `storage`, `svcconfig`, `linkpreview`, `ratelimit` | Sign-in and sessions, audit log, background jobs (a queue table in PostgreSQL), email, file storage drivers, third-party settings, link previews, rate limits. |
| `server/migrations` | Database migrations (`NNNN_name.up.sql` / `.down.sql`), embedded in the binary. |
| `packages/protocol` | `openapi.yaml` (REST) and `ws-events.schema.json` (WebSocket events): the contract between server and clients. Also the shared sync scenarios in `scenarios/`. |
| `packages/client-sdk` | TypeScript SDK: REST client, real-time connection, local store, sync and outbox. |
| `packages/i18n` | All user-visible text, `locales/en.json` and `locales/zh-Hans.json`. |
| `apps/web` | React web client: `src/pages/app` (the workspace), `src/pages/admin` (the admin console), `src/components`, `src/lib`. |
| `branding`, `scripts/brand` | Brand file, themes and the generator. |
| `deploy` | Dockerfile, Docker Compose, Caddy and the operator scripts. |
| `e2e` | Browser tests (Playwright) against a real server and database. |

The server is one Go process with PostgreSQL as its only dependency: no cache, message broker or search
engine. Queries are plain SQL with `pgx`. Full-text search uses PostgreSQL.

## Rules the code relies on

Keep these when you change things; the tests check most of them.

- **Every request is authorized on the server.** Handlers take the user from the session, never from
  the request, and check that the user may see the conversation (`s.access`). Never trust a user id,
  role or membership sent by a client.
- **Administrators cannot read private conversations.** Admin endpoints never return the content of
  direct messages, group messages or private channels. `server/internal/api/privacy_test.go` creates
  such conversations with a secret marker and calls **every route** as an admin who is not a member;
  a new route must be classified there or the test fails.
- **The contract is the source of truth.** Every request and response in the integration tests is
  checked against `packages/protocol/openapi.yaml` (`contract_test.go`), and the router must list the
  same operations as the spec. Change the spec together with the handler, then run
  `pnpm --filter @app/protocol generate` to update the generated types and
  [the API reference](api-reference.md).
- **Real-time sync.** Every message has a per-conversation sequence number (`seq`); edits, deletes and
  reactions are recorded as events with a per-conversation version; clients catch up after reconnecting
  with `GET .../messages?after_seq=` and `GET .../events`. Write messages and events in the same
  transaction, through the existing helpers, so clients never miss a change.
- **Migrations only move forward and only add.** Add a new numbered file; do not edit a released
  migration. Avoid changes that break the running version during an upgrade (renaming or dropping
  columns in use).
- **Logs** never contain message text or request bodies; mask email addresses, tokens and IP addresses.
- **Text** shown to users goes into `packages/i18n/locales/*.json`, never into components.
- **Brand**: no product name or brand colour in code; use the generated brand values and theme tokens.

## Common changes

**A new API endpoint.** Add the route in `server/internal/api/routes.go` and the handler next to
related ones; describe it in `openapi.yaml`; classify the route in `privacy_test.go`; add an
integration test that calls it (tests use a real PostgreSQL, see below); add the method to
`packages/client-sdk/src/api.ts`.

**A new WebSocket event.** Add it to `ws-events.schema.json`, send it from the server through the hub,
and handle it in `packages/client-sdk/src/client.ts`.

**A new table or column.** A new numbered migration: in your own migration set (see
[Keeping up with our releases](#keeping-up-with-our-releases)). `make dev` (or `app migrate`) applies it.

**New text in the UI.** Add the key to both locale files; the web client reads it with `tt('key')`.
`pnpm --filter @app/i18n test` checks that both languages have the same keys and valid placeholders.

**A new language.** Add `packages/i18n/locales/<code>.json` with every key and register it in
`packages/i18n/src/index.ts`. The tests list missing keys and mismatched placeholders.

### Extension points

For larger additions you can keep apart from the core (and carry across upgrades more easily), the core
has extension points that are empty unless something registers with them:

- **Server**: a `Module` (`server/internal/api/modules.go`) registered with `api.RegisterModule` can add
  routes under `/api/v1`, settings, keys in the workspace object of `GET /me`, and hooks that run when a
  message is notified or its content is deleted.
- **Web**: a `WebModule` (`apps/web/src/ext/types.ts`) can add a button, content or a dialog to each
  message, and sections to **Admin → Third-party services**. Modules are listed in the file that
  `@app-modules` resolves to (`apps/web/vite.config.ts`).

If you need a hook that does not exist, add a general one to the core rather than having the core name
your module.

## Tests

| Command | What it runs |
|---|---|
| `make test` | Go tests and web unit tests. Go integration tests need `TEST_DATABASE_URL` pointing at an empty PostgreSQL database. |
| `make ci` | Everything you should run before merging: starts a throwaway PostgreSQL and S3 store in Docker, runs `go vet`, `golangci-lint` and all Go tests, generates the brand, type-checks, unit-tests and builds the web client and packages, and checks licences. |
| `make e2e` | Browser tests against a real server and database (Docker). |
| `make licenses` | Checks every shipped dependency against the licence policy. |

Before adding a dependency, check its licence: `make licenses` refuses GPL, LGPL, AGPL, SSPL, RSAL,
BUSL, Elastic, Commons Clause, PolyForm and non-commercial licences, and anything it cannot identify
until you classify it in `scripts/licenses/allowlist.yaml` with a reason. Record new dependencies in
`THIRD_PARTY_LICENSES.md`.

## Keeping up with our releases

Upgrades are easier the less you change in place. Prefer adding files and using the extension points
over editing core files; keep your changes in a branch on top of our releases and merge each new release
into it.

Do not add your own files to `server/migrations`: those numbers belong to our releases, and a migration
numbered lower than the database's current version is never applied. Put your schema changes in a
migration set of your own instead: embed a folder of numbered migrations and register it with
`db.RegisterMigrations("<name>", fsys)` from an `init` function (`server/internal/db/db.go`). It is
tracked in its own version table, `schema_migrations_<name>`, and runs after the core migrations, so
your numbering never collides with ours. Like the optional modules, add tables there rather than
changing core tables, which our later migrations may also change. Test each upgrade on a copy of your
database first.
