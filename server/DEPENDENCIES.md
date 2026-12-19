# Server dependencies and licenses

Direct and indirect Go modules linked into the `app` binary (`go list -deps ./cmd/app`).
Licenses were read from each module's LICENSE file in the module cache where it was present; the rest follow the
upstream project's published license and are marked "to be re-verified" until a full license audit confirms them.

| Module | Version | License | Note |
|---|---|---|---|
| github.com/go-chi/chi/v5 | v5.5.0 | MIT | HTTP router (to be re-verified) |
| github.com/jackc/pgx/v5 | v5.13.0 | MIT | PostgreSQL driver and pool (to be re-verified) |
| github.com/golang-migrate/migrate/v4 | v4.20.1 | MIT | Embedded migrations (to be re-verified) |
| github.com/google/uuid | v1.6.0 | BSD-3-Clause | UUIDv7 ids |
| github.com/coder/websocket | v1.8.16 | ISC | WebSocket gateway |
| golang.org/x/crypto | v0.53.0 | BSD-3-Clause | argon2id |
| golang.org/x/image | v0.49.0 | BSD-3-Clause | thumbnails |
| golang.org/x/sync, x/sys, x/text | see go.mod | BSD-3-Clause | indirect |
| github.com/aws/aws-sdk-go-v2 (core, credentials, service/s3 and internal modules), github.com/aws/smithy-go | see go.mod | Apache-2.0 | S3-compatible storage driver (configured in the admin console) |
| github.com/jackc/pgerrcode, pgpassfile, pgservicefile, puddle/v2 | see go.mod | MIT | indirect (to be re-verified) |

Notes:
- golang-migrate lists `github.com/hashicorp/go-multierror` (MPL-2.0) in its module graph. It is **not linked** into the
  `app` binary (absent from `go list -deps ./cmd/app`); if that ever changes, MPL-2.0 code may only be shipped
  unmodified.
- No GPL / AGPL / SSPL / BUSL / non-commercial dependency is used. Update `THIRD_PARTY_LICENSES.md` at the repo root
  from this table (not touched by this task).
