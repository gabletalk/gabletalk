# Server

Single Go binary (`cmd/app`) backed by PostgreSQL. Migrations are embedded; `app serve` applies them on start.

## Run locally

```sh
export DATABASE_URL='postgres://user:pass@localhost:5432/app?sslmode=disable'
export APP_PUBLIC_URL='http://localhost:8080'
export APP_ENCRYPTION_KEY="$(openssl rand -base64 32)"
export SESSION_SECRET="$(openssl rand -hex 32)"
export COOKIE_SECURE=false            # plain-HTTP development only
export DEV_ALLOWED_ORIGINS='http://localhost:5173'   # optional: Vite dev server
go run ./cmd/app migrate
go run ./cmd/app admin create-owner --email owner@example.com   # prints a one-time password
go run ./cmd/app serve                # HTTP_ADDR defaults to :8080
```

Other commands: `app user purge-messages <user-id>`, `app version`.

## Tests

```sh
export TEST_DATABASE_URL='postgres://postgres:pw@localhost:5432/postgres?sslmode=disable'  # schema is dropped and recreated
go vet ./... && go test ./...
```
Without `TEST_DATABASE_URL` the database tests are skipped with a hint.

## Design notes

- Per-stream monotonically increasing `seq` (conversation, or thread root as its own stream).
- `client_msg_no` idempotency per sender, so retries return the original message.
- `event_version` / `change_seq` incremental sync for edits, deletes, reactions and conversation changes.
- `read_seq` as the unread floor; thread replies live in a separate stream and do not count in the parent.
- Strict server-side validation of seq ranges (negative values are rejected); clients clamp.
- Bounded per-connection send queue with disconnect on overflow (slow consumer protection).

Deliberately left out: cluster/slot/leader routing, batch-merged reads, multi-level caches, admission queues.
