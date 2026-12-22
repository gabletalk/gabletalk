# API reference

<!-- Generated from packages/protocol/openapi.yaml by `pnpm --filter @app/protocol reference`. Do not edit by hand. -->

The HTTP API of the server, under `/api/v1` on your own domain. The machine-readable description is `packages/protocol/openapi.yaml` (OpenAPI 3.0); the server's integration tests check every request and response against it. For a working bot that receives events and answers a slash command, see `examples/bot/`.

## Conventions

JSON bodies are application/json; charset=utf-8; the server rejects unknown request fields (VALIDATION_FAILED); clients must ignore unknown response fields. Timestamps are RFC 3339 UTC with milliseconds. Every response carries X-Request-Id. Signed-in requests also carry RateLimit-Limit, RateLimit-Remaining and RateLimit-Reset (seconds); 429 responses add Retry-After.

Authentication: web and desktop use the HttpOnly session cookie (__Host-session, or session when COOKIE_SECURE=false) and send X-CSRF-Token equal to the csrf_token cookie on POST, PUT, PATCH and DELETE; unsafe /api/v1 requests with a disallowed Origin header are rejected. Mobile clients send Authorization: Bearer <token> and need no CSRF token. A valid bearer header wins over the cookie. Bots send Authorization: Bearer bot_...; they may call only the routes their token's scopes allow (see BotScope), and open the WebSocket with conversations:read and messages:read.

Errors use one envelope: `{"error": {"code": "UPPER_SNAKE", "message": "...", "request_id": "...", "details": {...}}}`. Depend on `code` only; `message` is English text for developers. Every endpoint can also answer 401 (`UNAUTHENTICATED`, `SESSION_EXPIRED`), 429 (`RATE_LIMITED`) and 500 (`INTERNAL`); those are not repeated below.

## Bot tokens and signatures

An admin creates a bot account and issues it tokens with scopes. A bot token (`Authorization: Bearer bot_...`) may call only the endpoints marked with a scope below; any other endpoint answers 403 `BOT_FORBIDDEN`, and a token without the needed scope gets 403 `SCOPE_REQUIRED` with `details.scope`. Bots see only the conversations they are members of. A bot token with `conversations:read` and `messages:read` can also open the WebSocket (`GET /ws`) to receive the events of those conversations without exposing an address of its own.

Outbound events (see `BotEvent`) and slash command calls (see `SlashCommandInvocation`) are signed: `X-Signature: v1=<hex>` where `<hex>` is HMAC-SHA256 of `v1:<X-Signature-Timestamp>:<raw body>` with the secret shown when the subscription or command was created. Reject timestamps more than 5 minutes away from your clock and compare signatures in constant time.

## Contents

- [system](#system) (2)
- [realtime](#realtime) (1)
- [auth](#auth) (17)
- [users](#users) (11)
- [workspace](#workspace) (2)
- [presence](#presence) (1)
- [conversations](#conversations) (16)
- [pins](#pins) (3)
- [saved](#saved) (5)
- [sidebar](#sidebar) (5)
- [drafts](#drafts) (3)
- [messages](#messages) (8)
- [threads](#threads) (7)
- [reactions](#reactions) (3)
- [files](#files) (7)
- [sync](#sync) (2)
- [search](#search) (3)
- [integrations](#integrations) (6)
- [emoji](#emoji) (2)
- [bots](#bots) (21)
- [admin](#admin) (54)
- [mcp](#mcp) (17)
- [Schemas](#schemas)

## system

Health probes (outside /api/v1).

### `GET /healthz`

**Liveness probe**

Authentication: none.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `status` | string: `ok` | yes |  |

### `GET /readyz`

**Readiness probe (database and storage)**

Authentication: none.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `status` | string: `ready` | yes |  |

Errors:

- 503: UNAVAILABLE (database or storage)

## realtime

WebSocket gateway (outside /api/v1).

### `GET /ws`

**WebSocket upgrade**

Authenticates with the session cookie (Origin must be allowed) or Authorization: Bearer; never with a query-string token. Password-change and 2FA requirements apply. On success the connection is upgraded and the server first sends a hello frame. Frames are described by packages/protocol/ws-events.schema.json. Bot tokens need conversations:read and messages:read; a bot receives the events of the conversations it is a member of, can subscribe only to those, needs users:read to subscribe to presence (rejected with SCOPE_REQUIRED otherwise) and messages:write to send typing. Revoking the token or deactivating the bot closes its connections with code 4401.

Authentication: signed-in user, or a bot token with `conversations:read` and `messages:read`.

Errors:

- 400: Not a valid WebSocket handshake (written by the WebSocket library).
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session with a missing or disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, SCOPE_REQUIRED (bot token without conversations:read or messages:read; details.scope)
- 426: Upgrade Required (written by the WebSocket library).

## auth

Sign-in, sessions, password, invites and two-factor authentication.

### `POST /api/v1/auth/login`

**Sign in with email and password**

Authentication: none.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `email` | string | yes |  |
| `password` | string | yes |  |
| `client` | string: ``, `web`, `desktop`, `mobile` |  | Defaults to web (empty string also means web). mobile returns a bearer token instead of cookies. |
| `device_label` | string |  | Truncated to 100 characters. |

Response 200:

Type: [LoginSuccess](#loginsuccess) or [TotpChallenge](#totpchallenge)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule); email and password are required
- 403: CSRF_INVALID (Origin header not allowed), ACCOUNT_DEACTIVATED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (failed attempts per account and per IP); Retry-After

### `POST /api/v1/auth/login/totp`

**Second sign-in step with a TOTP code or a recovery code**

Authentication: none.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `challenge` | string | yes |  |
| `code` | string |  | 6-digit TOTP code. |
| `recovery_code` | string |  | Used instead of code when non-empty. |
| `client` | string: ``, `web`, `desktop`, `mobile` |  | Defaults to web (empty string also means web). mobile returns a bearer token instead of cookies. |
| `device_label` | string |  |  |

Response 200:

Type: [LoginSuccess](#loginsuccess)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: CSRF_INVALID (Origin header not allowed)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (5 attempts per challenge, plus per IP)

### `POST /api/v1/auth/password/forgot`

**Send a password reset email**

Authentication: none.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `email` | string |  |  |

Response 202 — Accepted (always, whether or not the email exists).

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: CSRF_INVALID (Origin header not allowed)
- 409: SMTP_NOT_CONFIGURED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (per IP and per email)

### `POST /api/v1/auth/password/reset`

**Set a new password with a reset token**

Authentication: none.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `token` | string | yes |  |
| `new_password` | string | yes |  |

Response 204 — Password changed; all sessions of the user are revoked.

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule), PASSWORD_POLICY_VIOLATION, RESET_TOKEN_INVALID
- 403: CSRF_INVALID (Origin header not allowed)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (per IP)

### `POST /api/v1/auth/join-request`

**Ask to join by email domain**

Authentication: none.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `email` | string |  |  |

Response 202 — Accepted (always). An invite email is sent only when the domain is allowed, join_by_domain is on and email is configured.

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: CSRF_INVALID (Origin header not allowed)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (per IP)

### `GET /api/v1/invites/{token}`

**Look up an invite**

Authentication: none.

| Parameter | In | Required | Description |
|---|---|---|---|
| `token` | path | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `workspace_name` | string | yes |  |
| `email` | string \| null | yes | Set when the invite is for one address. |
| `role` | string: `member`, `admin`, `guest` | yes |  |

Errors:

- 410: INVITE_INVALID (unknown, revoked, expired or used up)
- 429: RATE_LIMITED (per IP)

### `POST /api/v1/invites/{token}/accept`

**Accept an invite and create the account**

Authentication: none.

| Parameter | In | Required | Description |
|---|---|---|---|
| `token` | path | yes |  |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `display_name` | string | yes |  |
| `password` | string | yes |  |
| `email` | string |  | Required for generic invite links; ignored when the invite names an email. |
| `client` | string: ``, `web`, `desktop`, `mobile` |  | Defaults to web (empty string also means web). mobile returns a bearer token instead of cookies. |
| `device_label` | string |  |  |
| `timezone` | string |  | IANA zone of the browser; ignored when unknown. |

Response 201:

Type: [LoginSuccess](#loginsuccess)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule), PASSWORD_POLICY_VIOLATION
- 403: CSRF_INVALID (Origin header not allowed)
- 409: EMAIL_TAKEN
- 410: INVITE_INVALID
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (per IP)

### `POST /api/v1/auth/logout`

**Sign out the current session**

Authentication: signed-in user; bot tokens may not call it.

Response 204 — Signed out; cookies cleared.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/auth/sessions`

**My active sessions**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].id` | string (uuid) | yes |  |
| `items[].client` | string: `web`, `desktop`, `mobile` | yes |  |
| `items[].device_label` | string | yes |  |
| `items[].created_at` | string (date-time) | yes |  |
| `items[].last_seen_at` | string (date-time) | yes |  |
| `items[].current` | boolean | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/auth/sessions/{id}`

**Sign out one of my sessions**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 204 — Revoked.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/auth/sessions/revoke-others`

**Sign out all my other sessions**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `revoked` | integer (int64) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/auth/password/change`

**Change my password**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `current_password` | string | yes |  |
| `new_password` | string | yes |  |

Response 204 — Changed; other sessions revoked.

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule), PASSWORD_POLICY_VIOLATION
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 10 attempts per 15 minutes

### `GET /api/v1/auth/2fa`

**My two-factor status**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `enabled` | boolean | yes |  |
| `enabled_at` | string (date-time) \| null | yes |  |
| `recovery_codes_remaining` | integer (int64) | yes |  |
| `required` | boolean | yes | Whether the workspace requires 2FA for me. |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/auth/2fa/setup`

**Start enabling 2FA (generate a secret)**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `secret` | string | yes | Base32. |
| `otpauth_uri` | string | yes |  |

Errors:

- 400: VALIDATION_FAILED (2FA is already enabled)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/auth/2fa/enable`

**Confirm a TOTP code and enable 2FA**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `code` | string | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `recovery_codes` | string[] | yes | 10 one-time codes, shown only once. |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule); already enabled
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 10 attempts per 15 minutes

### `POST /api/v1/auth/2fa/disable`

**Disable 2FA**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `password` | string | yes |  |
| `code` | string | yes |  |

Response 204 — Disabled.

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (the workspace requires 2FA for you)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 10 attempts per 15 minutes

### `POST /api/v1/auth/2fa/recovery-codes`

**Regenerate recovery codes**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `password` | string | yes |  |
| `code` | string | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `recovery_codes` | string[] | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 10 attempts per 15 minutes

## users

The current user, preferences and the member directory.

### `GET /api/v1/me`

**Current user, preferences and workspace summary**

Allowed while a password change is required.

Authentication: signed-in user or any bot token.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `user` | [MeUser](#meuser) | yes |  |
| `prefs` | [Prefs](#prefs) | yes |  |
| `workspace` | [Workspace](#workspace) | yes |  |
| `two_factor_required` | boolean | yes | 2FA is required for me and not yet enabled. |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/me`

**Update my profile**

Omitted or null fields are left unchanged.

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `display_name` | string \| null |  |  |
| `title` | string \| null |  |  |
| `avatar_file_id` | string (uuid) \| null |  |  |
| `timezone` | string \| null |  |  |
| `locale` | string \| null |  | "" means follow the browser. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `user` | [SelfUser](#selfuser) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (display_name 1-80, title <= 120, known timezone, locale <= 16, avatar must be my purpose=avatar image upload)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/me/prefs`

**My preferences**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

Type: [Prefs](#prefs)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/me/prefs`

**Update my preferences**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `theme` | string \| null |  | 1-40 characters, or null for the workspace default. |
| `mode` | string: `light`, `dark`, `system` |  |  |
| `density` | string: `comfortable`, `compact` \| null |  |  |
| `sidebar` | object \| null |  |  |
| `notification_preview` | boolean |  |  |
| `default_notify` | string: `all`, `mentions`, `none` |  |  |
| `dnd_schedule` | [DndSchedule](#dndschedule) \| null |  |  |
| `keywords` | string[] |  | Replaces the whole list: at most 30, each at most 40 characters; blanks are dropped. |

Response 200:

Type: [Prefs](#prefs)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (including unknown keys)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/me/dnd`

**Start temporary do-not-disturb**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `until` | string (date-time) \| null |  | Future RFC 3339 time; wins over minutes. |
| `minutes` | integer (int64) \| null |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `dnd_until` | string (date-time) | yes |  |
| `dnd_active` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (give a future until, or minutes 1-43200)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/me/dnd`

**End temporary do-not-disturb**

Authentication: signed-in user; bot tokens may not call it.

Response 204 — Ended.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/me/presence`

**Set myself away, or back to automatic**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `mode` | string: `auto`, `away` | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `mode` | string: `auto`, `away` | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/me/status`

**Set my custom status**

Replaces the status. Everyone subscribed to my presence gets a presence frame with the new custom_status.

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `emoji` | string |  | One emoji (no letters or ASCII), or empty. |
| `text` | string |  | At most 100 characters; whitespace is collapsed. |
| `expires_at` | string (date-time) \| null |  | Future time, at most a year ahead; null or absent = until cleared. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `custom_status` | [CustomStatus](#customstatus) | yes |  |

Errors:

- 400: VALIDATION_FAILED (emoji, text, expires_at; emoji and text both empty)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/me/status`

**Clear my custom status**

Authentication: signed-in user; bot tokens may not call it.

Response 204 — Cleared.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/users`

**Member directory**

Ordered by display_name. email/locale only for admins.

Authentication: signed-in user, or a bot token with `users:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `q` | query |  | Matches display_name (substring) or email: by prefix for admins, otherwise only the whole address (hidden addresses cannot be guessed). |
| `ids` | query |  | Comma separated user ids, at most 100. |
| `include_deactivated` | query |  | Only the value true has an effect. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [User](#user)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit, ids), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/users/{id}`

**A user's profile**

Authentication: signed-in user, or a bot token with `users:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 200:

Type: [User](#user)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## workspace

Workspace information and client-side policies.

### `GET /api/v1/workspace/public`

**Public workspace info for the sign-in page**

Authentication: none.

Response 200:

Type: [PublicWorkspace](#publicworkspace)

### `GET /api/v1/workspace`

**Workspace info and client-side policies**

Authentication: signed-in user or any bot token.

Response 200:

Type: [Workspace](#workspace)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## presence

Online status.

### `GET /api/v1/presence`

**Presence of several users**

Authentication: signed-in user, or a bot token with `users:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `user_ids` | query |  | Comma separated user ids, at most 100. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].user_id` | string (uuid) | yes |  |
| `items[].status` | string: `online`, `away`, `offline` | yes |  |
| `items[].dnd_active` | boolean | yes |  |
| `items[].custom_status` | [CustomStatus](#customstatus) \| null | yes |  |

Errors:

- 400: VALIDATION_FAILED (user_ids)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## conversations

Channels, DMs and group DMs, membership and read positions.

### `GET /api/v1/conversations/browse`

**Channel browser (public channels only)**

Conversations here never include participant_ids.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `q` | query |  | Substring of the channel name. |
| `sort` | query |  | Default members. |
| `joined` | query |  | Default all. |
| `include_archived` | query |  | Only the value true has an effect. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [BrowseItem](#browseitem)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (joined, sort, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations`

**Create a channel, DM or group DM**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `Idempotency-Key` | header |  | Optional. Replays the first response (with Idempotent-Replay: true) for 24 hours; a different request with the same key gives 409 IDEMPOTENCY_CONFLICT. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `type` | string: `public_channel`, `private_channel`, `dm`, `group_dm` | yes |  |
| `name` | string |  | Channels: 1-80 letters, digits, hyphen, underscore; stored lowercase, spaces become hyphens, a leading # is dropped. |
| `topic` | string |  | Channels: at most 250 characters. |
| `description` | string |  | Channels: at most 1000 characters. |
| `user_ids` | string (uuid)[] |  | Channels: initial members (at most 500). group_dm: the other members (at least 2). |
| `user_id` | string (uuid) \| null |  | dm only: the other person (may be yourself). |

Response 200:

Type: [ConversationWithMembership](#conversationwithmembership)

Response 201:

Type: [ConversationWithMembership](#conversationwithmembership)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule), GROUP_TOO_LARGE; Idempotency-Key too long
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (can_create_channels is admins)
- 409: CHANNEL_NAME_TAKEN, IDEMPOTENCY_CONFLICT
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/conversations/{id}`

**A conversation and my membership**

Authentication: signed-in user, or a bot token with `conversations:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Response 200:

Type: [ConversationWithMembership](#conversationwithmembership)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/conversations/{id}`

**Change name, topic or description**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string \| null |  |  |
| `topic` | string \| null |  |  |
| `description` | string \| null |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (DMs have no topic; only channels have name/description; length limits)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, FORBIDDEN (name/description need a channel manager)
- 404: NOT_FOUND
- 409: CONVERSATION_ARCHIVED, CHANNEL_NAME_TAKEN
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/join`

**Join a public channel**

Authentication: signed-in user, or a bot token with `conversations:join`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Response 200:

Type: [ConversationWithMembership](#conversationwithmembership)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (also for non-public conversations and guests)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/leave`

**Leave a conversation**

Authentication: signed-in user, or a bot token with `conversations:join`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Response 204 — Left (also when not a member).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (details.reason=last_manager)
- 404: NOT_FOUND
- 409: CONVERSATION_MEMBERS_FIXED (direct messages cannot be left)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/conversations/{id}/members`

**Current members**

Ordered by joined_at.

Authentication: signed-in user, or a bot token with `conversations:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `q` | query |  | Substring of display_name. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].user_id` | string (uuid) | yes |  |
| `items[].role` | string: `member`, `manager` | yes |  |
| `items[].joined_at` | string (date-time) | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/members`

**Add members to a channel**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `user_ids` | string (uuid)[] | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `added` | string (uuid)[] | yes | Users that were not members before. |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (1-500 active users)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, FORBIDDEN
- 404: NOT_FOUND
- 409: CONVERSATION_MEMBERS_FIXED (dm, group_dm), CONVERSATION_ARCHIVED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/conversations/{id}/members/{user_id}`

**Make a member a manager or not**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `user_id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `role` | string: `member`, `manager` | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `user_id` | string (uuid) | yes |  |
| `role` | string: `member`, `manager` | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (managers only)
- 404: NOT_FOUND (also when the user is not a member)
- 409: CONVERSATION_MEMBERS_FIXED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/conversations/{id}/members/{user_id}`

**Remove a member from a channel**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `user_id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 204 — Removed (also when the user was not a member).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, FORBIDDEN (managers only)
- 404: NOT_FOUND
- 409: CONVERSATION_MEMBERS_FIXED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/archive`

**Archive a channel (managers)**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, FORBIDDEN
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/unarchive`

**Unarchive a channel (managers)**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, FORBIDDEN
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/convert`

**Convert a group DM into a private channel**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (only a group you belong to; channel name rules)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 409: CHANNEL_NAME_TAKEN
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/conversations/{id}/membership`

**My notification level, mute, star, hide, sidebar section**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `notify_level` | string: `default`, `all`, `mentions`, `none` \| null |  |  |
| `muted` | boolean \| null |  |  |
| `starred` | boolean \| null |  |  |
| `hidden` | boolean \| null |  |  |
| `section_id` | string (uuid) \| null |  | One of my sidebar sections (404 NOT_FOUND otherwise), or null for the built-in group. Absent = unchanged. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `membership` | [Membership](#membership) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER
- 404: NOT_FOUND
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/read`

**Report my read position (only moves forward)**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `last_read_seq` | integer (int64) | yes | Clamped to the stream's last_seq. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `last_read_seq` | integer (int64) | yes |  |
| `unread_count` | integer (int64) | yes |  |
| `mention_count` | integer (int64) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER
- 404: NOT_FOUND
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/unread`

**Mark unread from a message on**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `from_seq` | integer (int64) | yes | last_read_seq becomes min(from_seq - 1, last_seq). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `last_read_seq` | integer (int64) | yes |  |
| `unread_count` | integer (int64) | yes |  |
| `mention_count` | integer (int64) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER
- 404: NOT_FOUND
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## pins

Pinned messages.

### `GET /api/v1/conversations/{id}/pins`

**Pinned messages**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [PinnedMessage](#pinnedmessage)[] | yes | Newest pin first, at most 200. |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/conversations/{id}/pins/{message_id}`

**Pin a message**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `message_id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 204 — Done (idempotent).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER
- 404: NOT_FOUND (also when the message is in another conversation)
- 409: CONVERSATION_ARCHIVED, MESSAGE_DELETED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/conversations/{id}/pins/{message_id}`

**Unpin a message**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `message_id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 204 — Done (idempotent).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER
- 404: NOT_FOUND (also when the message is in another conversation)
- 409: CONVERSATION_ARCHIVED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## saved

Saved messages: a personal list for later (only the owner sees it).

### `GET /api/v1/me/saved`

**My saved messages**

The caller's own list, never anyone else's. state=open (default): newest saved first; state=done: newest done first. Items whose message was deleted or that the caller can no longer read stay in the list as placeholders (message null, unavailable set).

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `state` | query |  | open (default) or done. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 30; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [SavedItem](#saveditem)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (state, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/me/saved/ids`

**Ids of my saved messages that are not done, with their reminders**

Lets clients label the save action. At most 5000 ids, newest saved first; no content and no conversation ids.

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `message_ids` | string (uuid)[] | yes |  |
| `reminders` | object[] | yes | The reminders among those items. |
| `reminders[].message_id` | string (uuid) | yes |  |
| `reminders[].remind_at` | string (date-time) | yes |  |
| `reminders[].reminded_at` | string (date-time) \| null | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/me/saved/{message_id}`

**Save a message for later**

Needs read access to the message. Saving a message already in the list (done or not) moves it back to the top of the open tab; its reminder is kept unless remind_at is given. Sends saved.updated to the caller's connections.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `message_id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `remind_at` | string (date-time) \| null |  | Set (or with null, cancel) a reminder. At most a year ahead; up to a minute in the past counts as now. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `item` | [SavedItem](#saveditem) | yes |  |

Errors:

- 400: VALIDATION_FAILED (remind_at)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (no such message, or the caller cannot read it)
- 409: MESSAGE_DELETED, MESSAGE_NOT_SAVABLE (system messages)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/me/saved/{message_id}`

**Mark a saved message done or not done; set, move or cancel its reminder**

done=true also cancels the reminder; a new remind_at moves a done item back to in progress. done works on placeholders too; a new reminder needs read access (404 otherwise). Sends saved.updated to the caller's connections.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `message_id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `done` | boolean |  |  |
| `remind_at` | string (date-time) \| null |  | A new reminder time, or null to cancel. Same limits as for PUT. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `item` | [SavedItem](#saveditem) | yes |  |

Errors:

- 400: VALIDATION_FAILED (done, remind_at)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (not in the caller's list; or a reminder for a message the caller can no longer read)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/me/saved/{message_id}`

**Remove a message from my saved list**

Works on placeholders too. Sends saved.updated to the caller's connections.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `message_id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 204 — Removed.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (not in the caller's list)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## sidebar

My own sidebar sections (only the owner sees them).

### `GET /api/v1/me/sidebar/sections`

**My sidebar sections, in order**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [SidebarSection](#sidebarsection)[] | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/me/sidebar/sections`

**Create a section at the end**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | 1-40 characters; whitespace is collapsed. |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `section` | [SidebarSection](#sidebarsection) | yes |  |

Errors:

- 400: VALIDATION_FAILED (name)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 409: TOO_MANY_SECTIONS (50 already)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/me/sidebar/sections/order`

**Put my sections in this order**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `ids` | string (uuid)[] | yes | Every one of my sections, each once. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [SidebarSection](#sidebarsection)[] | yes |  |

Errors:

- 400: VALIDATION_FAILED (ids is not exactly my sections)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/me/sidebar/sections/{id}`

**Rename a section**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | 1-40 characters; whitespace is collapsed. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `section` | [SidebarSection](#sidebarsection) | yes |  |

Errors:

- 400: VALIDATION_FAILED (name)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (not one of my sections)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/me/sidebar/sections/{id}`

**Delete a section**

Its conversations go back to their built-in groups (each gets membership.changed).

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Response 204 — Deleted.

Errors:

- 400: VALIDATION_FAILED (id)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (not one of my sections)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## drafts

Unsent composer text, synced across my devices (only the owner sees it).

### `GET /api/v1/me/drafts`

**My drafts on every device**

Drafts whose conversation I can still read, newest first (at most 1000). Clients reconcile their local copies with this list after every (re)connect.

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [Draft](#draft)[] | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/me/drafts/{stream_id}`

**Save the text of one composer**

Last write wins. An empty body removes the draft (as DELETE). All my connections get draft.updated.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `stream_id` | path | yes | A conversation id (its composer) or a top-level message id (the composer of its thread). |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `body` | string | yes | Composer text (Markdown subset), at most 20000 characters. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `draft` | [Draft](#draft) | yes |  |

Response 204 — Removed (empty body).

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (not a conversation or top-level message the caller can read)
- 409: TOO_MANY_DRAFTS (1000 drafts already)
- 413: BODY_TOO_LARGE (request over 1 MiB, or body over 20000 characters)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/me/drafts/{stream_id}`

**Remove a draft**

204 whether or not there was one; works after losing access to the conversation. All my connections get draft.updated with an empty body when one was removed.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `stream_id` | path | yes | A conversation id (its composer) or a top-level message id (the composer of its thread). |

Response 204 — Removed.

Errors:

- 400: VALIDATION_FAILED (stream_id)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## messages

Sending, editing, deleting, history and change feeds.

### `GET /api/v1/me/mentions`

**Messages that mention me**

@me, @here expanded to me at send time, and @channel in conversations I belong to; newest first; never my own messages.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 30; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [MentionItem](#mentionitem)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/conversations/{id}/messages`

**History of a conversation by seq range**

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `before_seq` | query |  | Messages with seq < before_seq (newest first, returned ascending). |
| `after_seq` | query |  | Messages with seq > after_seq (oldest first). 0 means from the start. |
| `around_seq` | query |  | About limit/2 messages on each side; cannot be combined with before_seq or after_seq. |
| `limit` | query |  | Default 50; values above 200 are clamped to 200. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

Type: [History](#history)

Errors:

- 400: INVALID_SEQ_RANGE, VALIDATION_FAILED (limit)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/messages`

**Send a top-level message**

Authentication: signed-in user, or a bot token with `messages:write`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `client_msg_no` | string | yes | Client-generated idempotency key (scoped to the sender). A retry with the same value in the same conversation (or thread) replays the first message; a value already used elsewhere gives 409 IDEMPOTENCY_CONFLICT. |
| `body` | string |  | Markdown subset with mention links; may be empty when files are attached. |
| `file_ids` | string (uuid)[] \| null |  | My pending attachment uploads, at most 10. |
| `confirm_mention_all` | boolean |  | Required to mention everyone in channels above mention_confirm_threshold. |

Response 200:

Type: [SendMessageResponse](#sendmessageresponse)

Response 201:

Type: [SendMessageResponse](#sendmessageresponse)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (client_msg_no 1-64 required, empty body without files, at most 10 files, files must be my pending attachments)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, MENTION_ALL_FORBIDDEN
- 404: NOT_FOUND
- 409: CONVERSATION_ARCHIVED, IDEMPOTENCY_CONFLICT (client_msg_no already used elsewhere), MENTION_CONFIRM_REQUIRED
- 413: BODY_TOO_LARGE (body over 256 KiB, or text over 20000 characters)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 300 messages per minute per user

### `GET /api/v1/conversations/{id}/events`

**Edits, deletions, reactions and pins since a version**

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `after_version` | query | yes |  |
| `limit` | query |  | Default 100; values above 200 are clamped to 200. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

Type: [StreamEvents](#streamevents)

Errors:

- 400: VALIDATION_FAILED (after_version is required and >= 0; limit)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/messages/{id}/forward`

**Forward a message to a conversation**

Posts a new top-level message in the target conversation with a snapshot of this one (meta.forward) and copies of its attachments. The caller must be able to read the message and post in the target. Forwarding a forward passes on the original's snapshot. Content from a private channel, a DM or a group DM needs confirm_private, unless the target is the same conversation. Pushes message.created and notifies like any message.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Message to forward. Unreadable ids yield 404 NOT_FOUND. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation_id` | string (uuid) | yes | Target conversation. |
| `client_msg_no` | string | yes | Client-generated idempotency key (scoped to the sender). A retry with the same value in the same conversation (or thread) replays the first message; a value already used elsewhere gives 409 IDEMPOTENCY_CONFLICT. |
| `comment` | string |  | Optional text shown above the forwarded message (Markdown subset with mentions). |
| `confirm_private` | boolean |  | Required to forward content from a private channel, a DM or a group DM to another conversation. |
| `confirm_mention_all` | boolean |  | Required to mention everyone in the comment in channels above mention_confirm_threshold. |

Response 200:

Type: [SendMessageResponse](#sendmessageresponse)

Response 201:

Type: [SendMessageResponse](#sendmessageresponse)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (conversation_id and client_msg_no required)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORWARDING_DISABLED (workspace setting), NOT_A_MEMBER (target), MENTION_ALL_FORBIDDEN
- 404: NOT_FOUND (message or target conversation not readable)
- 409: MESSAGE_DELETED (the message or its original was deleted), MESSAGE_NOT_FORWARDABLE (system messages), FORWARD_CONFIRM_REQUIRED, CONVERSATION_ARCHIVED (target), IDEMPOTENCY_CONFLICT (client_msg_no already used elsewhere), MENTION_CONFIRM_REQUIRED
- 413: BODY_TOO_LARGE (request over 256 KiB, or comment over 20000 characters)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 300 messages per minute per user

### `GET /api/v1/messages/{id}`

**One message**

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Message id. |

Response 200:

Type: [MessageResponse](#messageresponse)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/messages/{id}`

**Edit my message**

Editing a thread reply that was also sent to the channel edits its channel copy too.

Authentication: signed-in user, or a bot token with `messages:write`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Message id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `body` | string |  |  |

Response 200:

Type: [MessageResponse](#messageresponse)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (empty body on a message without files)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, FORBIDDEN (not your message), EDIT_WINDOW_EXPIRED
- 404: NOT_FOUND
- 409: CONVERSATION_ARCHIVED, MESSAGE_DELETED
- 413: BODY_TOO_LARGE
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 300 per minute per user

### `DELETE /api/v1/messages/{id}`

**Delete a message (soft delete)**

Own messages within the delete window; admins may delete others' messages in public channels only (audited). Deleting a thread reply that was also sent to the channel deletes its channel copy too, and lowers the thread's reply_count (thread.updated is pushed to the conversation).

Authentication: signed-in user, or a bot token with `messages:write`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Message id. |

Response 204 — Deleted (idempotent).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, FORBIDDEN, EDIT_WINDOW_EXPIRED (delete window)
- 404: NOT_FOUND
- 409: CONVERSATION_ARCHIVED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## threads

Thread replies and followed threads.

### `GET /api/v1/me/threads`

**Threads I follow (display list)**

Ordered by last_reply_at, newest first.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `unread_only` | query |  | Only the value true has an effect. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [ThreadItem](#threaditem)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/threads/{root_message_id}/messages`

**Thread replies by seq range**

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `root_message_id` | path | yes | Top-level message id. |
| `before_seq` | query |  | Messages with seq < before_seq (newest first, returned ascending). |
| `after_seq` | query |  | Messages with seq > after_seq (oldest first). 0 means from the start. |
| `around_seq` | query |  | About limit/2 messages on each side; cannot be combined with before_seq or after_seq. |
| `limit` | query |  | Default 50; values above 200 are clamped to 200. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

Type: [History](#history)

Errors:

- 400: THREAD_NESTING_NOT_ALLOWED (the id is a thread reply), INVALID_SEQ_RANGE, VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/threads/{root_message_id}/messages`

**Reply in a thread**

Authentication: signed-in user, or a bot token with `messages:write`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `root_message_id` | path | yes | Top-level message id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `client_msg_no` | string | yes | Client-generated idempotency key (scoped to the sender). A retry with the same value in the same conversation (or thread) replays the first message; a value already used elsewhere gives 409 IDEMPOTENCY_CONFLICT. |
| `body` | string |  | Markdown subset with mention links; may be empty when files are attached. |
| `file_ids` | string (uuid)[] \| null |  | My pending attachment uploads, at most 10. |
| `confirm_mention_all` | boolean |  | Required to mention everyone in channels above mention_confirm_threshold. |
| `also_to_channel` | boolean |  | Also post a copy to the channel (returned as broadcast_message). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `message` | [Message](#message) | yes |  |
| `thread` | [ThreadState](#threadstate) | yes |  |
| `broadcast_message` | [Message](#message) |  |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `message` | [Message](#message) | yes |  |
| `thread` | [ThreadState](#threadstate) | yes |  |
| `broadcast_message` | [Message](#message) |  |  |

Errors:

- 400: THREAD_NESTING_NOT_ALLOWED (the id is a thread reply), VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (client_msg_no 1-64 required, empty body without files, at most 10 files, files must be my pending attachments)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER, MENTION_ALL_FORBIDDEN
- 404: NOT_FOUND
- 409: CONVERSATION_ARCHIVED, IDEMPOTENCY_CONFLICT (client_msg_no already used elsewhere), MESSAGE_DELETED (root deleted), MENTION_CONFIRM_REQUIRED
- 413: BODY_TOO_LARGE (body over 256 KiB, or text over 20000 characters)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 300 messages per minute per user

### `GET /api/v1/threads/{root_message_id}`

**Thread summary and my thread state**

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `root_message_id` | path | yes | Top-level message id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `root_message` | [Message](#message) | yes |  |
| `thread` | [ThreadState](#threadstate) | yes |  |
| `membership` | [ThreadMembership](#threadmembership) | yes |  |

Errors:

- 400: THREAD_NESTING_NOT_ALLOWED (the id is a thread reply)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/threads/{root_message_id}/events`

**Changes in a thread since a version**

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `root_message_id` | path | yes | Top-level message id. |
| `after_version` | query | yes |  |
| `limit` | query |  | Default 100; values above 200 are clamped to 200. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

Type: [StreamEvents](#streamevents)

Errors:

- 400: THREAD_NESTING_NOT_ALLOWED (the id is a thread reply), VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/threads/{root_message_id}/follow`

**Follow or unfollow a thread**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `root_message_id` | path | yes | Top-level message id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `following` | boolean | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `membership` | [ThreadMembership](#threadmembership) | yes |  |

Errors:

- 400: THREAD_NESTING_NOT_ALLOWED (the id is a thread reply), VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/threads/{root_message_id}/read`

**Report my read position in a thread**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `root_message_id` | path | yes | Top-level message id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `last_read_seq` | integer (int64) | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `last_read_seq` | integer (int64) | yes |  |
| `unread_count` | integer (int64) | yes |  |

Errors:

- 400: THREAD_NESTING_NOT_ALLOWED (the id is a thread reply), VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## reactions

Emoji reactions.

### `PUT /api/v1/messages/{id}/reactions/{emoji}`

**Add my reaction**

Authentication: signed-in user, or a bot token with `messages:write`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Message id. |
| `emoji` | path | yes | URL-encoded emoji sequence (structural check, no fixed list). |

Response 204 — Done (idempotent).

Errors:

- 400: VALIDATION_FAILED (not an emoji; more than 20 different emoji on the message)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER
- 404: NOT_FOUND
- 409: CONVERSATION_ARCHIVED, MESSAGE_DELETED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 300 per minute per user

### `DELETE /api/v1/messages/{id}/reactions/{emoji}`

**Remove my reaction**

Authentication: signed-in user, or a bot token with `messages:write`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Message id. |
| `emoji` | path | yes | URL-encoded emoji sequence (structural check, no fixed list). |

Response 204 — Done (idempotent).

Errors:

- 400: VALIDATION_FAILED (not an emoji)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, NOT_A_MEMBER
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 300 per minute per user

### `GET /api/v1/messages/{id}/reactions`

**Who reacted with what**

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Message id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].emoji` | string | yes |  |
| `items[].count` | integer (int64) | yes |  |
| `items[].users` | object[] | yes | First 50 users. |
| `items[].users[].user_id` | string (uuid) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## files

Uploads, file info and signed content URLs.

### `GET /files/{id}/content`

**File bytes through a signed URL**

Authorised by the signature only (no cookie). Responses carry Content-Disposition, a sandbox CSP and Cache-Control: private, max-age=300.

Authentication: none.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |
| `exp` | query | yes | Unix expiry time (part of the signature). |
| `disposition` | query |  | Part of the signature; defaults to attachment. inline is downgraded to attachment for types that are unsafe to render. |
| `sig` | query | yes | Signature from download_url / thumb_url / logo_url. |
| `Range` | header |  | Optional byte range. |

Response 200 — The bytes, with the stored MIME type.

Response 206 — Partial content for a Range request.

Response 302 — The file lives in an S3-compatible storage in redirect mode (set by the owner in the admin console): Location is a presigned bucket URL valid 5 minutes, carrying the same Content-Type and Content-Disposition. Cache-Control: no-store.

Errors:

- 403: FORBIDDEN (invalid, expired or missing signature; bad disposition)
- 404: NOT_FOUND
- 416: Range not satisfiable (plain text from net/http).
- 503: STORAGE_UNAVAILABLE (the storage holding the file cannot be reached)

### `GET /files/{id}/thumb`

**Thumbnail bytes through a signed URL**

Authorised by the signature only (no cookie). Responses carry Content-Disposition, a sandbox CSP and Cache-Control: private, max-age=300. Thumbnails are image/jpeg or image/png; 404 when there is no thumbnail.

Authentication: none.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |
| `exp` | query | yes | Unix expiry time (part of the signature). |
| `disposition` | query |  | Part of the signature; defaults to attachment. inline is downgraded to attachment for types that are unsafe to render. |
| `sig` | query | yes | Signature from download_url / thumb_url / logo_url. |
| `Range` | header |  | Optional byte range. |

Response 200 — The bytes, with the stored MIME type.

Response 206 — Partial content for a Range request.

Response 302 — The file lives in an S3-compatible storage in redirect mode (set by the owner in the admin console): Location is a presigned bucket URL valid 5 minutes, carrying the same Content-Type and Content-Disposition. Cache-Control: no-store.

Errors:

- 403: FORBIDDEN (invalid, expired or missing signature; bad disposition)
- 404: NOT_FOUND
- 416: Range not satisfiable (plain text from net/http).
- 503: STORAGE_UNAVAILABLE (the storage holding the file cannot be reached)

### `GET /api/v1/conversations/{id}/files`

**Files shared in a conversation**

Newest first.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. Invalid or unreadable ids yield 404 NOT_FOUND. |
| `mime_prefix` | query |  | For example image/. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [ConversationFile](#conversationfile)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/files`

**Upload a file**

Authentication: signed-in user, or a bot token with `files:write`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `Idempotency-Key` | header |  | Optional. Replays the first response (with Idempotent-Replay: true) for 24 hours; a different request with the same key gives 409 IDEMPOTENCY_CONFLICT. |

Request body:

`multipart/form-data`

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `mime` | string | yes | Sniffed by the server. |
| `size_bytes` | integer (int64) | yes |  |
| `purpose` | string: `attachment`, `avatar`, `logo` | yes |  |
| `status` | string: `pending` | yes |  |

Errors:

- 400: VALIDATION_FAILED (not multipart, no file, more than one file, bad purpose, avatars and logos must be images); Idempotency-Key too long
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (purpose=logo needs an admin)
- 409: IDEMPOTENCY_CONFLICT
- 413: FILE_TOO_LARGE
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 120 uploads per minute per user
- 503: STORAGE_UNAVAILABLE (the active storage cannot be written; there is no fallback to local disk)

### `GET /api/v1/files/{id}`

**File info and short-lived signed URLs**

Authentication: signed-in user, or a bot token with `files:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `mime` | string | yes |  |
| `size_bytes` | integer (int64) | yes |  |
| `width` | integer (int64) \| null | yes |  |
| `height` | integer (int64) \| null | yes |  |
| `download_url` | string | yes | Relative signed URL (/files/{id}/content?...), valid 5 minutes. |
| `thumb_url` | string \| null | yes | Relative signed URL, or null without a thumbnail. |
| `url_expires_at` | string (date-time) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (also when the caller may not read the file, or the message it was attached to was deleted)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/files/{id}/thumb`

**Thumbnail at a stable, cacheable URL**

The same bytes as thumb_url, checked against the caller's session or token instead of a signature, at a URL that never changes. Served with nosniff, a sandbox CSP, an ETag and Cache-Control: private, max-age=31536000, immutable, since a file's bytes never change. Always streamed, also from an object store set to redirect downloads. 404 while the file has no thumbnail (it is made in the background after upload).

Authentication: signed-in user, or a bot token with `files:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 200 — The thumbnail.

Response 304 — Not modified (If-None-Match).

Errors:

- 403: ACCOUNT_DEACTIVATED, PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, GUESTS_DISABLED
- 404: NOT_FOUND (unknown file, no access, or its message was deleted)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s
- 503: STORAGE_UNAVAILABLE

### `GET /api/v1/files/{id}/inline`

**File content for showing in the page, at a stable, cacheable URL**

The file itself, checked against the caller's session or token, at a URL that never changes. Images, PDF and plain text are sent with Content-Disposition inline, anything else as attachment; always with nosniff and a sandbox CSP. Cache-Control: private, max-age=31536000, immutable, with an ETag; supports Range. When the file sits in an object store set to redirect downloads, the answer is 302 to a presigned URL with Cache-Control: private, max-age=240.

Authentication: signed-in user, or a bot token with `files:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 200 — The file.

Response 206 — Partial content (Range).

Response 302 — Redirect to a presigned object-store URL (redirect download mode).

Response 304 — Not modified (If-None-Match).

Errors:

- 403: ACCOUNT_DEACTIVATED, PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, GUESTS_DISABLED
- 404: NOT_FOUND (unknown file, no access, or its message was deleted)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s
- 503: STORAGE_UNAVAILABLE

## sync

Incremental sync for local caches.

### `GET /api/v1/sync/conversations`

**Incremental conversation sync**

Returns changes after cursor, ordered by change_seq. A change is returned only once no transaction still open holds a smaller change_seq (one numbered earlier may commit later); until then it waits for a later sync, usually well under a second. So done=true means caught up as of now, and next_cursor never skips a change.

Authentication: signed-in user, or a bot token with `conversations:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `cursor` | query | yes | next_cursor of the previous page; 0 for the first request. |
| `limit` | query |  | Default 100; values above 200 are clamped to 200. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [SyncConversationItem](#syncconversationitem)[] | yes | Ascending by change_seq. |
| `next_cursor` | integer (int64) | yes | Pass back as cursor, even after an empty page. |
| `done` | boolean | yes | Stop only when done is true. |

Errors:

- 400: INVALID_CURSOR (missing or not a non-negative integer), VALIDATION_FAILED (limit)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/sync/threads`

**Incremental sync of followed threads**

Threads I follow that changed after cursor (same ordering and waiting rule as GET /sync/conversations). A thread that stopped being one of mine (unfollowed, its conversation left, or its last reply deleted) comes once as a removal record with membership.following=false: drop it. Its root_message is then reduced to ids and position, shaped like a deleted message, and thread counts are 0. A first sync (cursor 0) has no removal records.

Authentication: signed-in user, or a bot token with `messages:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `cursor` | query | yes | next_cursor of the previous page; 0 for the first request. |
| `limit` | query |  | Default 100; values above 200 are clamped to 200. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [ThreadItem](#threaditem)[] | yes | Ascending by change_seq; change_seq is always present here. |
| `next_cursor` | integer (int64) | yes |  |
| `done` | boolean | yes |  |

Errors:

- 400: INVALID_CURSOR, VALIDATION_FAILED (limit)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## search

Message, file and quick search.

### `GET /api/v1/search/messages`

**Full-text message search**

Newest first; only conversations I can read.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `q` | query | yes |  |
| `in` | query |  | Conversation id; may be repeated. |
| `from` | query |  | Sender user id. |
| `created_after` | query |  |  |
| `created_before` | query |  |  |
| `has_file` | query |  | Only the value true has an effect. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 30; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [MentionItem](#mentionitem)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: QUERY_TOO_SHORT, VALIDATION_FAILED (in, from, created_after, created_before, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 120 searches per minute per user

### `GET /api/v1/search/files`

**Search files by name**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `q` | query | yes |  |
| `in` | query |  | Conversation id; may be repeated. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 30; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].file` | [MessageFile](#messagefile) | yes |  |
| `items[].message_id` | string (uuid) | yes |  |
| `items[].conversation` | [ConversationRef](#conversationref) | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: QUERY_TOO_SHORT, VALIDATION_FAILED, INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 120 searches per minute per user

### `GET /api/v1/search/quick`

**Quick switcher (channels and people)**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `q` | query |  | May be a single character; empty returns empty lists. People match by display_name, or by email (prefix for admins, otherwise the whole address). |
| `limit` | query |  | Default 10; values above 50 are clamped to 50. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversations` | [BrowseItem](#browseitem)[] | yes |  |
| `users` | [User](#user)[] | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## integrations

Incoming webhooks.

### `POST /hooks/{token}`

**Post a message through an incoming webhook**

The token in the path is the credential; no cookie, no CSRF. Every call is recorded in webhook_calls. A webhook posts on its creator's behalf: while the creator is deactivated, or is no longer a member of the private channel, it answers 404 like a revoked one.

Authentication: none.

| Parameter | In | Required | Description |
|---|---|---|---|
| `token` | path | yes | The webhook token (the credential). |
| `Idempotency-Key` | header |  | Used as client_msg_no when the body has none. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `text` | string | yes | Markdown subset; mentions are not parsed. |
| `client_msg_no` | string |  | Idempotency key scoped to this webhook (max 64). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `message_id` | string (uuid) | yes |  |
| `seq` | integer (int64) | yes |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `message_id` | string (uuid) | yes |  |
| `seq` | integer (int64) | yes |  |

Errors:

- 400: VALIDATION_FAILED (Content-Type is not application/json, empty text, bad JSON, client_msg_no too long)
- 404: NOT_FOUND (unknown or revoked token, or the channel no longer exists)
- 409: CONVERSATION_ARCHIVED
- 413: BODY_TOO_LARGE (body over 256 KiB or text over 20000 characters)
- 429: RATE_LIMITED (120 per minute per webhook)

### `GET /api/v1/webhooks`

**Webhooks I created**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [Webhook](#webhook)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/webhooks`

**Create an incoming webhook for a channel**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `Idempotency-Key` | header |  | Optional. Replays the first response (with Idempotent-Replay: true) for 24 hours; a different request with the same key gives 409 IDEMPOTENCY_CONFLICT. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation_id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `display_name` | string |  | Defaults to name. |
| `avatar_file_id` | string (uuid) \| null |  |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `webhook` | [Webhook](#webhook) | yes |  |
| `url` | string | yes | Contains the token; shown only now. |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (name 1-80, display_name <= 80, channels only, avatar must be my purpose=avatar upload)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (webhook_creators policy)
- 404: NOT_FOUND
- 409: CONVERSATION_ARCHIVED, IDEMPOTENCY_CONFLICT
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/webhooks/{id}`

**Rename a webhook or change its avatar**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Webhook id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string \| null |  |  |
| `display_name` | string \| null |  |  |
| `avatar_file_id` | string (uuid) \| null |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `webhook` | [Webhook](#webhook) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (also for others' webhooks unless admin)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/webhooks/{id}/rotate`

**New token (an admin's rotate also re-enables a revoked webhook)**

The caller must be able to read the webhook's channel (for a private channel: be a member, admins included). Only an admin re-enables a revoked webhook; the creator gets 409 WEBHOOK_REVOKED and creates a new one instead.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Webhook id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `webhook` | [Webhook](#webhook) | yes |  |
| `url` | string | yes | Contains the new token; shown only now. |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), NOT_A_MEMBER (the caller cannot read the webhook's channel), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 409: WEBHOOK_REVOKED (the webhook is revoked and the caller is not an admin)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/webhooks/{id}/revoke`

**Disable a webhook**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Webhook id. |

Response 204 — Revoked (idempotent).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## emoji

Custom emoji (admins add them; everyone signed in uses them).

### `GET /api/v1/emoji`

**Custom emoji of the workspace**

Every signed-in user, guests included. Clients reload this on every sync and apply emoji.changed events in between.

Authentication: signed-in user, or a bot token with `users:read`.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [CustomEmoji](#customemoji)[] | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, GUESTS_DISABLED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/emoji/{name}/image`

**A custom emoji image**

The re-encoded image (PNG, or GIF when animated), served with nosniff and a sandbox CSP. With v equal to the current hash the response is cacheable for a year.

Authentication: signed-in user, or a bot token with `users:read`.

| Parameter | In | Required | Description |
|---|---|---|---|
| `name` | path | yes | Emoji name (a-z, 0-9, _ and -). Unknown or invalid names yield 404 NOT_FOUND. |
| `v` | query |  | Hash from the emoji URL (cache key). |

Response 200 — The image.

Response 304 — Not modified (If-None-Match).

Errors:

- 403: ACCOUNT_DEACTIVATED, PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, GUESTS_DISABLED
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## bots

Bot accounts and their API tokens (admins and owners).

### `GET /api/v1/admin/bots`

**Bot accounts with their tokens (never the secrets)**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [Bot](#bot)[] | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/bots`

**Create a bot account**

A bot is a member that cannot sign in; it calls the API with tokens issued below and reads only the conversations it is added to. At most 100 bots. Audited.

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `display_name` | string | yes | 1-80 characters. |
| `description` | string |  | At most 250 characters. |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `bot` | [Bot](#bot) | yes |  |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 409: LIMIT_REACHED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/bots/{id}`

**Rename a bot or change its description**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Bot user id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `display_name` | string |  |  |
| `description` | string |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `bot` | [Bot](#bot) | yes |  |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/bots/{id}`

**Deactivate a bot**

Deactivates the account and revokes every token; its event subscriptions and slash commands stop. Messages it sent stay. Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Bot user id. |

Response 204 — Done.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/bots/{id}/reactivate`

**Reactivate a bot**

Tokens revoked at deactivation stay revoked; issue new ones. Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Bot user id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `bot` | [Bot](#bot) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/bots/{id}/tokens`

**Issue an API token**

The secret is returned once and never again; only its hash is stored. A bot can have at most 10 active tokens. Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Bot user id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | 1-80 characters, to tell tokens apart. |
| `scopes` | [BotScope](#botscope)[] | yes |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `token` | [BotToken](#bottoken) | yes |  |
| `secret` | string | yes | bot_ followed by 43 characters. Send it as Authorization: Bearer <secret>. |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 409: BOT_DEACTIVATED, LIMIT_REACHED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/bots/{id}/tokens/{token_id}`

**Revoke an API token**

Takes effect at once. Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Bot user id. |
| `token_id` | path | yes | Token id. |

Response 204 — Done.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/event-subscriptions`

**Event subscriptions**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `bot_id` | query |  | Only this bot's subscriptions. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [EventSubscription](#eventsubscription)[] | yes |  |
| `event_types` | [EventType](#eventtype)[] | yes |  |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/event-subscriptions`

**Subscribe a bot to events**

The server POSTs events from the conversations the bot is a member of to url, signed with the secret returned here once (see BotEvent). The URL may be on an internal network: only admins create subscriptions. At most 5 per bot. Audited (without the URL).

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `bot_id` | string (uuid) | yes |  |
| `url` | string | yes | http or https, no credentials, at most 2000 characters. Redirects are not followed. |
| `event_types` | [EventType](#eventtype)[] | yes |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `subscription` | [EventSubscription](#eventsubscription) | yes |  |
| `secret` | string | yes | whsec_ followed by 43 characters; shown once. |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 409: BOT_DEACTIVATED, LIMIT_REACHED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/event-subscriptions/{id}`

**Change or switch off a subscription**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Subscription id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `url` | string |  |  |
| `event_types` | [EventType](#eventtype)[] |  |  |
| `enabled` | boolean |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `subscription` | [EventSubscription](#eventsubscription) | yes |  |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 409: BOT_DEACTIVATED (enabling a subscription of a deactivated bot)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/event-subscriptions/{id}`

**Delete a subscription and its delivery records**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Subscription id. |

Response 204 — Done.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/event-subscriptions/{id}/rotate-secret`

**Replace the signing secret**

The old secret stops working at once. The new one is returned once. Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Subscription id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `secret` | string | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/event-subscriptions/{id}/ping`

**Send a test event**

Sends a signed ping event now (5-second timeout, no retry) and reports the answer. 20 per minute.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Subscription id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `delivered` | boolean | yes |  |
| `status_code` | integer \| null | yes |  |
| `error` | string \| null | yes | TIMEOUT, CONNECTION_FAILED, INVALID_URL or HTTP_<status>. |
| `event_id` | string (uuid) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/event-subscriptions/{id}/deliveries`

**Delivery records (newest first, kept 14 days)**

Status only: never the event body.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Subscription id. |
| `state` | query |  | pending, delivered or failed. |
| `cursor` | query |  | From next_cursor. |
| `limit` | query |  | 1-100, default 50. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [EventDelivery](#eventdelivery)[] | yes |  |
| `next_cursor` | string \| null | yes |  |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/commands`

**Slash commands the caller can run**

Built-in commands (invite, topic, mute, unmute) first, then the workspace's custom commands. Guests get only the built-in ones.

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [CommandInfo](#commandinfo)[] | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, BOT_FORBIDDEN, NOT_A_MEMBER, and the permission errors of the matching action
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/conversations/{id}/commands`

**Run a slash command in a conversation**

The caller must be a member. Built-in commands follow the same permissions as the matching action (/invite: add members, /topic: change the topic, /mute and /unmute: the caller's own notification setting). A custom command is sent as a signed POST (see SlashCommandInvocation) to its URL, which must answer within 3 seconds; it gets only the text typed after the command, never conversation content. 30 per minute.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Conversation id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `command` | string | yes | Command name, with or without the leading /. |
| `text` | string |  | What follows the command, at most 4000 characters. |
| `thread_root_id` | string (uuid) |  | Run it in this thread: an in_channel answer is posted as a reply. |

Response 200:

Type: [CommandResult](#commandresult)

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, BOT_FORBIDDEN, NOT_A_MEMBER, and the permission errors of the matching action
- 404: COMMAND_NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s
- 502: COMMAND_FAILED, details.reason: TIMEOUT, CONNECTION_FAILED, INVALID_URL, HTTP_<status> or INVALID_RESPONSE

### `GET /api/v1/admin/slash-commands`

**Custom slash commands**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [SlashCommand](#slashcommand)[] | yes |  |
| `builtin` | string[] | yes | Reserved names. |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/slash-commands`

**Add a custom slash command**

Runs as the given bot: an in_channel answer is posted by the bot in conversations it is a member of. The secret is returned once. At most 100 commands. Audited (without the URL).

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `bot_id` | string (uuid) | yes |  |
| `name` | string | yes | 1-32 characters: a-z, 0-9, _ and -. A leading / is dropped. |
| `description` | string |  | At most 100 characters. |
| `usage_hint` | string |  | At most 100 characters, e.g. [branch]. |
| `url` | string | yes | http or https, no credentials, at most 2000 characters. Redirects are not followed. |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `command` | [SlashCommand](#slashcommand) | yes |  |
| `secret` | string | yes | whsec_ followed by 43 characters; shown once. |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 409: COMMAND_NAME_TAKEN, BOT_DEACTIVATED, LIMIT_REACHED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/slash-commands/{id}`

**Change or switch off a command**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Command id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `description` | string |  | At most 100 characters. |
| `usage_hint` | string |  | At most 100 characters, e.g. [branch]. |
| `url` | string |  | http or https, no credentials, at most 2000 characters. Redirects are not followed. |
| `enabled` | boolean |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `command` | [SlashCommand](#slashcommand) | yes |  |

Errors:

- 400: VALIDATION_FAILED
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 409: BOT_DEACTIVATED (enabling a command of a deactivated bot)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/slash-commands/{id}`

**Delete a command**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Command id. |

Response 204 — Done.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/slash-commands/{id}/rotate-secret`

**Replace the signing secret**

The old secret stops working at once. The new one is returned once. Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Command id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `secret` | string | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

## admin

Administration (admins; some operations owners only).

### `GET /api/v1/admin/dashboard`

**Dashboard counts**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `range` | query |  | Default 7d. |
| `tz` | query |  | IANA zone known to PostgreSQL; default UTC. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `members` | object | yes |  |
| `members.total` | integer (int64) | yes | Active members. |
| `members.active_in_range` | integer (int64) | yes |  |
| `members.deactivated` | integer (int64) | yes |  |
| `members.new_in_range` | integer (int64) | yes |  |
| `messages` | object | yes |  |
| `messages.total` | integer (int64) | yes |  |
| `messages.in_range` | integer (int64) | yes |  |
| `messages.previous_range` | integer (int64) | yes |  |
| `series` | object[] | yes | One row per day, oldest first; the last row is today. |
| `series[].date` | string (date) | yes | YYYY-MM-DD in tz. |
| `series[].messages` | integer (int64) | yes |  |
| `series[].active_senders` | integer (int64) | yes |  |
| `tz` | string | yes |  |
| `storage` | object | yes |  |
| `storage.files_bytes` | integer (int64) | yes |  |
| `storage.driver` | string | yes |  |
| `health` | object | yes |  |
| `health.database` | string: `ok`, `error` | yes |  |
| `health.storage` | string: `ok`, `error` | yes |  |
| `health.version` | string | yes |  |
| `health.jobs` | object | yes |  |
| `health.jobs.queued` | integer (int64) | yes |  |
| `health.jobs.dead` | integer (int64) | yes |  |
| `email` | object | yes |  |
| `email.configured` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (range, tz)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/dashboard/export`

**Daily counts as CSV**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `range` | query |  | Default 7d. |
| `tz` | query |  | IANA zone known to PostgreSQL; default UTC. |

Response 200 — CSV with the header date,messages,active_senders; one row per day.

Errors:

- 400: VALIDATION_FAILED (range, tz)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 5 exports per minute per user

### `GET /api/v1/admin/jobs`

**Background jobs (no payloads)**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `state` | query |  | Default dead. |
| `cursor` | query |  | next_cursor of the previous page (a job id). |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].id` | integer (int64) | yes |  |
| `items[].kind` | string | yes |  |
| `items[].attempts` | integer (int64) | yes |  |
| `items[].last_error` | string \| null | yes |  |
| `items[].run_at` | string (date-time) | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (state, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/jobs/retry-all`

**Re-queue every dead job**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `retried` | integer (int64) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/jobs/{id}/retry`

**Re-queue a dead job**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Job id (an integer, not a UUID). |

Response 204 — Re-queued.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND (not a dead job)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/members`

**All members**

Ordered by display_name.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `q` | query |  | Substring of display_name or email. |
| `role` | query |  | Exact role. |
| `status` | query |  | Exact status. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [AdminMember](#adminmember)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/invite`

**Invite people by email**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `Idempotency-Key` | header |  | Optional. Replays the first response (with Idempotent-Replay: true) for 24 hours; a different request with the same key gives 409 IDEMPOTENCY_CONFLICT. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `emails` | string[] | yes |  |
| `role` | string: ``, `member`, `admin`, `guest` |  | Default member; admin needs an owner. guest needs the guest_accounts setting, at least one channel and, for links, one email address. |
| `expires_in_s` | integer (int64) |  | 60 to 7776000; 0 or omitted means 7 days. |
| `channel_ids` | string (uuid)[] \| null |  | Extra channels to join on sign-up (at most 50): public channels, or private channels the inviter belongs to; never DMs, groups or archived channels. A guest joins only these. |
| `email` | string \| null |  | Accepted by the decoder but ignored here. |
| `max_uses` | integer (int64) |  | Accepted by the decoder but ignored here (always 1). |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `invites` | [Invite](#invite)[] | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (1-100 emails, role, expires_in_s); Idempotency-Key too long
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), OWNER_REQUIRED (inviting an admin)
- 409: SMTP_NOT_CONFIGURED, EMAIL_TAKEN (details.email), IDEMPOTENCY_CONFLICT
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/invites`

**Invites (no tokens)**

Newest first.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `state` | query |  |  |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [Invite](#invite)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (state, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/invites`

**Create an invite link**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `Idempotency-Key` | header |  | Optional. Replays the first response (with Idempotent-Replay: true) for 24 hours; a different request with the same key gives 409 IDEMPOTENCY_CONFLICT. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `email` | string \| null |  | Empty or null means a generic link. |
| `role` | string: ``, `member`, `admin`, `guest` |  | Default member; admin needs an owner. guest needs the guest_accounts setting, at least one channel and, for links, one email address. |
| `expires_in_s` | integer (int64) |  | 60 to 7776000; 0 or omitted means 7 days. |
| `channel_ids` | string (uuid)[] \| null |  | Extra channels to join on sign-up (at most 50): public channels, or private channels the inviter belongs to; never DMs, groups or archived channels. A guest joins only these. |
| `max_uses` | integer (int64) |  | Default 1. |
| `emails` | string[] \| null |  | Accepted by the decoder but ignored here. |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `invite` | [Invite](#invite) | yes |  |
| `url` | string | yes | Contains the token; shown only now. |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (email, role, expires_in_s, max_uses 1-10000 and 1 for an email invite); Idempotency-Key too long
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), OWNER_REQUIRED (inviting an admin)
- 409: IDEMPOTENCY_CONFLICT
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/invites/{id}`

**Revoke an invite**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Invalid UUIDs yield 404 NOT_FOUND. |

Response 204 — Revoked (idempotent).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/emoji`

**Custom emoji with who added them**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `limit` | integer | yes | Most custom emoji a workspace can have. |
| `items` | [CustomEmoji](#customemoji)[] | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/emoji`

**Add a custom emoji**

PNG, JPEG, GIF or WebP, at most 1 MiB and 4096x4096. The server re-encodes it: static images become PNG scaled to fit 128x128; animated GIFs up to 128x128 and 300 frames stay animated; larger GIFs keep their first frame. Audited (refusals too). Sends emoji.changed to every connection.

Authentication: signed-in user; bot tokens may not call it.

Request body:

`multipart/form-data`

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `emoji` | [CustomEmoji](#customemoji) | yes |  |

Errors:

- 400: VALIDATION_FAILED (name; file, with details.reason: format = not a PNG, JPEG, GIF or WebP image; pixels = over 4096x4096; frames = over 300; too_large = over 256 KiB after re-encoding; unreadable)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 409: EMOJI_NAME_TAKEN, EMOJI_LIMIT_REACHED
- 413: FILE_TOO_LARGE
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/emoji/{name}`

**Delete a custom emoji**

Reactions and message text that use it stay and show :name: as text. Audited. Sends emoji.changed to every connection.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `name` | path | yes | Emoji name (a-z, 0-9, _ and -). Unknown or invalid names yield 404 NOT_FOUND. |

Response 204 — Deleted.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/members/{id}`

**Change a member's role**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `role` | string: `owner`, `admin`, `member` | yes | A guest can be promoted; nobody can be turned into a guest (invite a guest account instead). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `user` | [SelfUser](#selfuser) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), OWNER_REQUIRED (granting or revoking admin/owner)
- 404: NOT_FOUND
- 409: LAST_OWNER
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/{id}/deactivate`

**Deactivate a member**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |

Response 204 — Deactivated; sessions revoked and WebSockets closed.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), FORBIDDEN (target has an equal or higher role, or is the caller: use the personal endpoints for your own account)
- 404: NOT_FOUND
- 409: LAST_OWNER
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/{id}/reactivate`

**Reactivate a member**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |

Response 204 — Reactivated.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), FORBIDDEN (target has an equal or higher role, or is the caller: use the personal endpoints for your own account)
- 404: NOT_FOUND
- 409: VALIDATION_FAILED (anonymized accounts cannot be reactivated)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/{id}/2fa/reset`

**Remove a member's 2FA**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |

Response 204 — Reset.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), FORBIDDEN (target has an equal or higher role, or is the caller: use the personal endpoints for your own account)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/{id}/sessions/revoke`

**Sign a member out everywhere**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `revoked` | integer (int64) | yes |  |

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), FORBIDDEN (target has an equal or higher role, or is the caller: use the personal endpoints for your own account)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/{id}/password/reset`

**Email a member a reset link**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |

Response 202 — Queued.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), FORBIDDEN (target has an equal or higher role, or is the caller: use the personal endpoints for your own account)
- 404: NOT_FOUND (also for inactive users)
- 409: SMTP_NOT_CONFIGURED
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/{id}/password/reset-link`

**Create a one-time reset link**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |
| `Idempotency-Key` | header |  | Optional. Replays the first response (with Idempotent-Replay: true) for 24 hours; a different request with the same key gives 409 IDEMPOTENCY_CONFLICT. |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `url` | string | yes | Contains the token; shown only now; valid 24 hours. |
| `expires_at` | string (date-time) | yes |  |

Errors:

- 400: VALIDATION_FAILED (Idempotency-Key too long)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), FORBIDDEN (target has an equal or higher role, or is the caller: use the personal endpoints for your own account)
- 404: NOT_FOUND (also for inactive users)
- 409: IDEMPOTENCY_CONFLICT
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/members/{id}/anonymize`

**Anonymize a member (irreversible)**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | User id. |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `confirm` | boolean | yes | Must be true. |

Response 204 — Anonymized.

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (confirm must be true)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), FORBIDDEN (target has an equal or higher role, or is the caller: use the personal endpoints for your own account)
- 404: NOT_FOUND
- 409: LAST_OWNER
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/conversations`

**All channels (metadata only for private ones)**

Ordered by name. Never returns dm or group_dm.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `type` | query |  |  |
| `q` | query |  | Substring of the name. |
| `archived` | query |  | true: only archived; false: only active; omitted: both. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [AdminChannel](#adminchannel)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (type, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/conversations/{id}/archive`

**Archive any channel**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Channel id (404 for dm and group_dm). |

Response 204 — Done.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/conversations/{id}/unarchive`

**Unarchive any channel**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Channel id (404 for dm and group_dm). |

Response 204 — Done.

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/conversations/{id}/make-private`

**Turn a public channel private**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Channel id (404 for dm and group_dm). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [ChannelMetadata](#channelmetadata) | yes |  |

Errors:

- 400: VALIDATION_FAILED (already private)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/conversations/{id}`

**Set or unset a default channel**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Channel id (404 for dm and group_dm). |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `is_default` | boolean | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (is_default required; public channels only)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/settings`

**Workspace settings**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

Type: [WorkspaceSettings](#workspacesettings)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/settings`

**Change workspace settings**

Send only the keys to change. The response is the same shape as GET.

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string |  |  |
| `logo_file_id` | string (uuid) \| null |  |  |
| `allowed_email_domains` | string[] |  | Owner only; at most 100, no @, space or /. |
| `join_by_domain` | boolean |  | Owner only. |
| `invite_policy` | string: `admins`, `members` |  | Owner only. |
| `channel_invite_scope` | string: `members`, `managers` |  |  |
| `can_create_channels` | string: `everyone`, `admins` |  |  |
| `mention_all_scope` | string: `everyone`, `managers`, `admins` |  |  |
| `mention_confirm_threshold` | integer (int64) |  |  |
| `edit_window_s` | integer (int64) \| null |  |  |
| `delete_window_s` | integer (int64) \| null |  |  |
| `max_upload_bytes` | integer (int64) |  |  |
| `group_dm_max_members` | integer (int64) |  |  |
| `default_theme` | string \| null |  |  |
| `default_density` | string: `comfortable`, `compact` |  |  |
| `webhook_creators` | string: `admins`, `members` |  |  |
| `notification_preview` | string: `allow`, `hidden` |  |  |
| `allow_forwarding` | boolean |  | Whether members can forward messages. |
| `link_previews` | boolean |  | Whether the server fetches previews of links in new messages. Turning it off keeps existing previews. |
| `guest_accounts` | boolean |  | Owner only. Allows guest accounts. Turning it off locks every guest out at once (GUESTS_DISABLED) without deleting them. |
| `privacy_notice_url` | string \| null |  | Owner only. http(s) address of the organization's privacy notice, linked from the app's privacy page; null removes it. |
| `mcp_access` | string: `off`, `read`, `read_write` |  | Owner only. Whether employees may connect AI apps over MCP, and whether those apps may also act (send, react, save, mark read). Default off. Turning it off refuses every token at once. |
| `mcp_conversation_scope` | string: `all`, `public_only` |  | Owner only. public_only keeps direct messages and private channels away from AI apps. |
| `mcp_client_registration` | string: `open`, `allowlist` |  | Owner only. allowlist: only apps an owner allowed or added can be connected. |
| `mcp_personal_tokens` | boolean |  | Owner only. Lets employees create personal tokens for AI apps without OAuth. Turning it off refuses existing ones. |

Response 200:

Type: [WorkspaceSettings](#workspacesettings)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (unknown or invalid key; logo must be my purpose=logo upload)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner), OWNER_REQUIRED (allowed_email_domains, join_by_domain, invite_policy)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/security`

**Security settings**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

Type: [SecuritySettings](#securitysettings)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/security`

**Change security settings**

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `require_2fa` | string: `off`, `admins`, `all` |  |  |
| `session_ttl_s` | integer (int64) |  |  |
| `password_policy` | [PasswordPolicy](#passwordpolicy) |  |  |

Response 200:

Type: [SecuritySettings](#securitysettings)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule) (unknown or invalid key)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/services/smtp`

**Outgoing email settings (owner only)**

Secrets are never returned; only whether they are set and a short hint.

Authentication: signed-in user; bot tokens may not call it.

Response 200:

Type: [SMTPSettings](#smtpsettings)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/admin/services/smtp`

**Save outgoing email settings**

Sends a test message to the calling owner first and saves only if it succeeds. Takes effect without a restart. Omit password to keep the stored one.

Authentication: signed-in user; bot tokens may not call it.

Request body:

Type: [SMTPInput](#smtpinput)

Response 200:

Type: [SMTPSettings](#smtpsettings)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 409: SERVICE_MANAGED_BY_ENV (set by environment variables; read-only in the console)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 422: SERVICE_TEST_FAILED (the connectivity test failed; message carries the provider's reason)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/services/smtp`

**Remove outgoing email settings (email switched off)**

Authentication: signed-in user; bot tokens may not call it.

Response 204 — No content

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 409: SERVICE_MANAGED_BY_ENV (set by environment variables; read-only in the console)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/services/smtp/test`

**Send a test message with the given settings without saving**

Authentication: signed-in user; bot tokens may not call it.

Request body:

Type: [SMTPInput](#smtpinput)

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `ok` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 422: SERVICE_TEST_FAILED (the connectivity test failed; message carries the provider's reason)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/storage/backends`

**File storage backends (owner only)**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

Type: [StorageBackendList](#storagebackendlist)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/storage/backends`

**Add an S3-compatible storage**

Writes, reads and deletes a probe object first; saved only if that succeeds. Does not switch uploads to it.

Authentication: signed-in user; bot tokens may not call it.

Request body:

Type: [StorageBackendInput](#storagebackendinput)

Response 201:

Type: [StorageBackend](#storagebackend)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 409: SERVICE_MANAGED_BY_ENV (set by environment variables; read-only in the console)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 422: SERVICE_TEST_FAILED (the connectivity test failed; message carries the provider's reason)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/storage/backends/test`

**Test storage settings without saving**

Authentication: signed-in user; bot tokens may not call it.

Request body:

Type: [StorageBackendInput](#storagebackendinput)

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `ok` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 422: SERVICE_TEST_FAILED (the connectivity test failed; message carries the provider's reason)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PATCH /api/v1/admin/storage/backends/{id}`

**Change a storage**

Authentication: signed-in user; bot tokens may not call it.

Request body:

Type: [StorageBackendInput](#storagebackendinput)

Response 200:

Type: [StorageBackend](#storagebackend)

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 404: NOT_FOUND
- 409: SERVICE_MANAGED_BY_ENV, BACKEND_READ_ONLY (builtin or environment storage), BACKEND_IN_USE (endpoint, bucket or prefix cannot change while the storage holds files or is active)
- 413: BODY_TOO_LARGE (request body over 1 MiB)
- 422: SERVICE_TEST_FAILED (the connectivity test failed; message carries the provider's reason)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/storage/backends/{id}`

**Delete an empty, inactive storage**

Authentication: signed-in user; bot tokens may not call it.

Response 204 — No content

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 404: NOT_FOUND
- 409: SERVICE_MANAGED_BY_ENV, BACKEND_READ_ONLY, BACKEND_IN_USE (active or still holds files)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/storage/backends/{id}/activate`

**Send new uploads to this storage**

Existing files keep being read from the storage they were written to.

Authentication: signed-in user; bot tokens may not call it.

Response 200:

Type: [StorageBackend](#storagebackend)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 404: NOT_FOUND
- 409: SERVICE_MANAGED_BY_ENV (set by environment variables; read-only in the console)
- 422: SERVICE_TEST_FAILED (the connectivity test failed; message carries the provider's reason)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/webhooks`

**All incoming webhooks**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `conversation_id` | query |  |  |
| `state` | query |  | Other values are ignored. |
| `cursor` | query |  | Opaque next_cursor from the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [Webhook](#webhook)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (conversation_id, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `POST /api/v1/admin/webhooks/{id}/revoke`

**Disable anyone's webhook**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Webhook id. |

Response 204 — Revoked (idempotent).

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 404: NOT_FOUND
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/webhooks/{id}/calls`

**Recent calls of a webhook**

Newest first. An unknown webhook id gives an empty list, not 404.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes | Webhook id. |
| `cursor` | query |  | next_cursor of the previous page. |
| `limit` | query |  | Default 50; values above 100 are clamped to 100. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].at` | string (date-time) | yes |  |
| `items[].status_code` | integer (int64) | yes |  |
| `items[].error_code` | string \| null | yes |  |
| `items[].ip_masked` | string \| null | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/retention`

**Message retention policies (owner only)**

The workspace policy and every channel with its own value. Direct messages and group DMs always follow the workspace policy.

Authentication: signed-in user; bot tokens may not call it.

Response 200:

Type: [RetentionSettings](#retentionsettings)

Errors:

- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/admin/retention`

**Set the workspace retention policy (owner only)**

A change that keeps less than what applies now needs confirm and takes effect after grace_s (24 hours), so it can be undone; until then the previous value applies. Keeping more applies at once. Audited (retention.update). The sweep runs hourly, deletes expired messages and their attachments for good and writes retention.purge audit entries with counts only.

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `keep_days` | integer \| null | yes | Days to keep messages; null keeps them forever. |
| `confirm` | boolean |  | Required (true) when the change keeps less than what applies now. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `policy` | [RetentionPolicy](#retentionpolicy) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 409: RETENTION_CONFIRM_REQUIRED: the change keeps less than what applies now. details: messages and files it will delete, keep_days, effective_at. Nothing was changed; send it again with confirm.
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `PUT /api/v1/admin/retention/conversations/{id}`

**Give a channel its own retention policy (owner only)**

Public and private channels only (metadata only: the owner does not need to be a member). Same confirmation and grace rules as the workspace policy. Sends conversation.updated to the members.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `keep_days` | integer \| null | yes | Days to keep messages; null keeps them forever. |
| `confirm` | boolean |  | Required (true) when the change keeps less than what applies now. |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `policy` | [RetentionPolicy](#retentionpolicy) | yes |  |

Errors:

- 400: VALIDATION_FAILED (invalid JSON, unknown field, or a field rule), RETENTION_CHANNELS_ONLY (dm or group_dm)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 404: NOT_FOUND
- 409: RETENTION_CONFIRM_REQUIRED: the change keeps less than what applies now. details: messages and files it will delete, keep_days, effective_at. Nothing was changed; send it again with confirm.
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `DELETE /api/v1/admin/retention/conversations/{id}`

**Put a channel back on the workspace policy (owner only)**

Needs confirm=true when the workspace policy keeps less than the channel's own value; then it takes effect after grace_s.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |
| `confirm` | query |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `policy` | [RetentionPolicy](#retentionpolicy) | yes |  |

Errors:

- 400: RETENTION_CHANNELS_ONLY (dm or group_dm)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (members), OWNER_REQUIRED (admins)
- 404: NOT_FOUND
- 409: RETENTION_CONFIRM_REQUIRED: the change keeps less than what applies now. details: messages and files it will delete, keep_days, effective_at. Nothing was changed; send it again with confirm.
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/ai-apps`

**AI apps (MCP clients)**

Every client someone connected or tried, with how many people use it. Never shows conversations or messages.

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [AdminAIApp](#adminaiapp)[] | yes |  |

### `POST /api/v1/admin/ai-apps`

**Add an AI app by hand (owner)**

For deployments that cannot fetch Client ID Metadata Documents, or apps that support neither those nor registration. The client is allowed at once. Audited.

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes |  |
| `redirect_uris` | string[] | yes |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `client` | [AdminAIApp](#adminaiapp) | yes |  |

### `PATCH /api/v1/admin/ai-apps/{id}`

**Allow or block an AI app (owner)**

allowed matters in allowlist mode. Blocking ends every grant of the client and refuses its tokens. Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `allowed` | boolean |  |  |
| `blocked` | boolean |  |  |

Response 204 — Updated

### `DELETE /api/v1/admin/ai-apps/{id}`

**Remove an AI app (owner)**

Deletes the client and its grants. A metadata-document client can come back when someone connects it again (unless the workspace uses an allowlist). Audited.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Response 204 — Removed

### `GET /api/v1/admin/ai-apps/calls`

**MCP call log**

Who used which AI app, which tool and how many items came back. No conversation, query or content.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `user_id` | query |  |  |
| `cursor` | query |  |  |
| `limit` | query |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [MCPCall](#mcpcall)[] | yes |  |
| `next_cursor` | string \| null | yes |  |
| `has_more` | boolean | yes |  |

### `GET /api/v1/admin/audit`

**Audit log**

Newest first.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `actor_id` | query |  |  |
| `action` | query |  | Prefix match, for example user. |
| `target_type` | query |  |  |
| `target_id` | query |  |  |
| `result` | query |  |  |
| `from` | query |  |  |
| `to` | query |  |  |
| `cursor` | query |  | next_cursor of the previous page. |
| `limit` | query |  | Default 50; values above 200 are clamped to 200. Values below 1 are rejected (VALIDATION_FAILED). |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [AuditEntry](#auditentry)[] | yes |  |
| `next_cursor` | string \| null | yes | Opaque cursor for the next page; null when has_more is false. |
| `has_more` | boolean | yes |  |

Errors:

- 400: VALIDATION_FAILED (actor_id, from, to, limit), INVALID_CURSOR
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s

### `GET /api/v1/admin/audit/export`

**Audit log as CSV**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `actor_id` | query |  |  |
| `action` | query |  | Prefix match, for example user. |
| `target_type` | query |  |  |
| `target_id` | query |  |  |
| `result` | query |  |  |
| `from` | query | yes |  |
| `to` | query | yes |  |

Response 200 — CSV: id,at,actor_id,actor_kind,action,target_type,target_id,result,ip_masked,details (at most 200000 rows). The export itself is audited.

Errors:

- 400: VALIDATION_FAILED (from and to required, range positive and at most one year, actor_id)
- 403: ACCOUNT_DEACTIVATED, CSRF_INVALID (cookie session without a valid X-CSRF-Token, or a disallowed Origin), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED, FORBIDDEN (not an admin or owner)
- 429: RATE_LIMITED (1200 requests per minute per user, plus endpoint limits); Retry-After header and details.retry_after_s; 5 exports per minute per user

## mcp

MCP service for AI apps, its OAuth authorization server, and the employee's view of connected apps.

### `GET /mcp`

**Not supported (stateless server)**

The server keeps no sessions; GET answers 405 once the caller is authenticated.

Authentication: signed-in user; bot tokens may not call it.

Errors:

- 404: NOT_FOUND (the MCP service is off)

### `POST /mcp`

**MCP endpoint (Streamable HTTP, stateless)**

Model Context Protocol endpoint for AI apps (protocol 2026-07-28 and earlier versions the SDK negotiates). Answers 404 while mcp_access is off. Authorization: Bearer with an OAuth access token (oat_...) or, when the owner allows them, a personal token (pat_...). Without a valid token: 401 with WWW-Authenticate naming the protected resource metadata. A read-only token calling a write tool (Mcp-Method tools/call, Mcp-Name of a write tool) gets 403 with error="insufficient_scope". Tools run as the employee: the same membership and privacy rules as the REST API apply. 60 calls per minute per token; at most 5000 items read per employee per day.

Authentication: signed-in user; bot tokens may not call it.

Request body:

Type: object

Response 200:

Type: object

Response 202 — Notification accepted; no body.

Errors:

- 403: INSUFFICIENT_SCOPE, CLIENT_NOT_ALLOWED, MCP_NOT_ALLOWED (guest), PASSWORD_CHANGE_REQUIRED, TWO_FACTOR_ENROLL_REQUIRED
- 404: NOT_FOUND (the MCP service is off)
- 429: RATE_LIMITED

### `GET /.well-known/oauth-protected-resource`

**Protected resource metadata (RFC 9728)**

Same document as /.well-known/oauth-protected-resource/mcp. 404 while the MCP service is off.

Authentication: none.

Response 200:

Type: [ProtectedResourceMetadata](#protectedresourcemetadata)

Errors:

- 404: NOT_FOUND

### `GET /.well-known/oauth-protected-resource/mcp`

**Protected resource metadata of /mcp (RFC 9728)**

Authentication: none.

Response 200:

Type: [ProtectedResourceMetadata](#protectedresourcemetadata)

Errors:

- 404: NOT_FOUND

### `GET /.well-known/oauth-authorization-server`

**Authorization server metadata (RFC 8414)**

registration_endpoint is present only while mcp_client_registration is open.

Authentication: none.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `issuer` | string | yes |  |
| `authorization_endpoint` | string | yes |  |
| `token_endpoint` | string | yes |  |
| `revocation_endpoint` | string | yes |  |
| `registration_endpoint` | string |  |  |
| `response_types_supported` | string[] | yes |  |
| `response_modes_supported` | string[] |  |  |
| `grant_types_supported` | string[] | yes |  |
| `code_challenge_methods_supported` | string[] | yes |  |
| `token_endpoint_auth_methods_supported` | string[] | yes |  |
| `revocation_endpoint_auth_methods_supported` | string[] |  |  |
| `scopes_supported` | string[] | yes |  |
| `client_id_metadata_document_supported` | boolean | yes |  |
| `authorization_response_iss_parameter_supported` | boolean | yes |  |

Errors:

- 404: NOT_FOUND

### `GET /oauth/authorize`

**Authorization endpoint**

Authorization code flow with PKCE (S256 only). client_id is an https URL of a Client ID Metadata Document, a dynamically registered id or one the owner added. A valid request is stored for 10 minutes and the browser goes to the consent page (/connect/authorize?request=...). An unknown client or redirect URI is shown on that page (?error=...) and never redirected to; other errors go back to the redirect URI with error, state and iss.

Authentication: none.

| Parameter | In | Required | Description |
|---|---|---|---|
| `response_type` | query |  |  |
| `client_id` | query |  |  |
| `redirect_uri` | query |  |  |
| `code_challenge` | query |  |  |
| `code_challenge_method` | query |  |  |
| `scope` | query |  | mcp:read and/or mcp:write; anything else is ignored. |
| `state` | query |  |  |
| `resource` | query |  | Must be this server's /mcp URL when given (RFC 8707). |

Response 302 — To the consent page, or back to the client with an error.

Errors:

- 404: NOT_FOUND (the MCP service is off)

### `POST /oauth/token`

**Token endpoint**

grant_type=authorization_code (code, redirect_uri, code_verifier, client_id) or refresh_token (refresh_token, client_id). Access tokens last 1 hour; refresh tokens 30 days and are replaced on every use. A reused authorization code or refresh token revokes the whole grant.

Authentication: none.

Request body:

`application/x-www-form-urlencoded`

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `access_token` | string | yes |  |
| `token_type` | string: `Bearer` | yes |  |
| `expires_in` | integer | yes |  |
| `refresh_token` | string | yes |  |
| `scope` | string | yes |  |

Errors:

- 400: invalid_request, invalid_grant, invalid_target, unsupported_grant_type
- 404: NOT_FOUND (the MCP service is off)
- 429: slow_down

### `POST /oauth/revoke`

**Token revocation (RFC 7009)**

Revoking a refresh token ends the whole grant. An unknown token is not an error.

Authentication: none.

Request body:

`application/x-www-form-urlencoded`

Response 200 — OK

Errors:

- 400: invalid_request
- 404: NOT_FOUND (the MCP service is off)

### `POST /oauth/register`

**Dynamic client registration (RFC 7591)**

Deprecated by MCP 2026-07-28 in favour of Client ID Metadata Documents; kept for older clients. Only while mcp_client_registration is open. Registers a public client (token_endpoint_auth_method none). A registration nobody approves within 24 hours is deleted. 20 per hour per address.

Authentication: none.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `client_name` | string | yes |  |
| `redirect_uris` | string[] | yes |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `client_id` | string | yes |  |
| `client_id_issued_at` | integer |  |  |
| `client_name` | string | yes |  |
| `redirect_uris` | string[] | yes |  |
| `grant_types` | string[] |  |  |
| `response_types` | string[] |  |  |
| `token_endpoint_auth_method` | string | yes |  |

Errors:

- 400: invalid_client_metadata, invalid_redirect_uri
- 403: access_denied (allowlist mode)
- 404: NOT_FOUND (the MCP service is off)
- 429: slow_down

### `GET /api/v1/oauth/requests/{id}`

**An authorization request, for the consent page**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `request` | [OAuthRequest](#oauthrequest) | yes |  |

Errors:

- 403: MCP_NOT_ALLOWED (guest), CLIENT_NOT_ALLOWED
- 404: OAUTH_REQUEST_EXPIRED; NOT_FOUND (the MCP service is off)

### `POST /api/v1/oauth/requests/{id}/approve`

**Allow the AI app**

Records the grant (capped by mcp_access) and returns the client's redirect URI with a one-time code (valid 1 minute), state and iss. Audited as mcp.grant.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Response 200:

Type: [OAuthRedirect](#oauthredirect)

### `POST /api/v1/oauth/requests/{id}/deny`

**Refuse the AI app**

Returns the client's redirect URI with error=access_denied.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Response 200:

Type: [OAuthRedirect](#oauthredirect)

### `GET /api/v1/me/ai-apps`

**My connected AI apps and personal tokens**

Authentication: signed-in user; bot tokens may not call it.

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `apps` | [AIAppGrant](#aiappgrant)[] | yes |  |
| `personal_tokens` | [PersonalToken](#personaltoken)[] | yes |  |

Errors:

- 403: MCP_NOT_ALLOWED (guest)
- 404: NOT_FOUND (the MCP service is off)

### `DELETE /api/v1/me/ai-apps/{id}`

**Disconnect an AI app**

Ends the grant and every token it issued. Audited as mcp.revoke.

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Response 204 — Disconnected

### `GET /api/v1/me/ai-apps/calls`

**What my AI apps did**

My MCP tool calls, newest first, kept 90 days. Shows the conversation a call touched (only to me).

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `cursor` | query |  |  |
| `limit` | query |  |  |

Response 200:

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [MCPCall](#mcpcall)[] | yes |  |
| `next_cursor` | string \| null | yes |  |
| `has_more` | boolean | yes |  |

### `POST /api/v1/me/personal-tokens`

**Create a personal token**

Only while mcp_personal_tokens is on. The secret (pat_...) is returned once; it works only on /mcp. At most 5; must expire within 1-90 days. Audited.

Authentication: signed-in user; bot tokens may not call it.

Request body:

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes |  |
| `scopes` | string: `mcp:read`, `mcp:write`[] |  |  |
| `expires_in_days` | integer | yes |  |

Response 201:

| Field | Type | Required | Description |
|---|---|---|---|
| `token` | [PersonalToken](#personaltoken) | yes |  |
| `secret` | string | yes |  |

### `DELETE /api/v1/me/personal-tokens/{id}`

**Revoke a personal token**

Authentication: signed-in user; bot tokens may not call it.

| Parameter | In | Required | Description |
|---|---|---|---|
| `id` | path | yes |  |

Response 204 — Revoked

## Schemas

### CommandInfo

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes | Without the leading /. |
| `builtin` | boolean | yes | Built-in commands have no description here: clients show their own localized text. |
| `description` | string | yes |  |
| `usage_hint` | string | yes |  |
| `bot_id` | string (uuid) \| null | yes |  |

### CommandResult

| Field | Type | Required | Description |
|---|---|---|---|
| `response_type` | string: `ephemeral`, `in_channel` | yes | ephemeral: show text to the caller only. in_channel: message was posted by the command's bot. |
| `text` | string \| null | yes | Answer of a custom command, for the caller only. |
| `message` | [Message](#message) \| null | yes |  |
| `builtin` | object \| null | yes | Result of a built-in command, for a localized notice: command, and added (user ids) for invite, topic for topic, muted for mute and unmute. |
| `builtin.command` | string | yes |  |
| `builtin.added` | string (uuid)[] |  |  |
| `builtin.topic` | string |  |  |
| `builtin.muted` | boolean |  |  |
| `notice` | string: `BOT_NOT_IN_CONVERSATION`, `BOT_CANNOT_POST` \| null | yes | Why an in_channel answer was shown only to the caller. |

### SlashCommand

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `bot_id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `description` | string | yes |  |
| `usage_hint` | string | yes |  |
| `url` | string | yes |  |
| `enabled` | boolean | yes |  |
| `created_by` | string (uuid) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

### SlashCommandInvocation

Body of the POST to a custom command's URL (not an endpoint of this server). Signed like BotEvent (X-Signature over 'v1:<timestamp>:<raw body>' with the command's secret; X-Event-Id is the invocation_id, X-Event-Type is slash_command). Answer within 3 seconds with 2xx and an optional JSON body {text, response_type: ephemeral|in_channel}; mentions in the text are not parsed. For longer work answer at once and post later with a bot token.

| Field | Type | Required | Description |
|---|---|---|---|
| `type` | string: `slash_command` | yes |  |
| `invocation_id` | string (uuid) | yes |  |
| `command` | string | yes | With the leading /. |
| `text` | string | yes |  |
| `user` | object | yes |  |
| `user.id` | string (uuid) |  |  |
| `user.display_name` | string |  |  |
| `conversation` | object | yes |  |
| `conversation.id` | string (uuid) |  |  |
| `conversation.type` | string |  |  |
| `thread_root_id` | string (uuid) \| null | yes |  |
| `bot_id` | string (uuid) | yes |  |
| `created_at` | string (date-time) | yes |  |

### EventType

mention: the bot was @-mentioned by name (@channel and @here do not count). member.joined is also sent when the bot itself is added. A bot never gets events it caused.

Type: string: `message.created`, `message.updated`, `message.deleted`, `reaction.added`, `reaction.removed`, `member.joined`, `member.left`, `mention`

### EventSubscription

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `bot_id` | string (uuid) | yes |  |
| `url` | string | yes |  |
| `event_types` | [EventType](#eventtype)[] | yes |  |
| `enabled` | boolean | yes |  |
| `created_by` | string (uuid) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |
| `last_delivery` | object \| null | yes |  |
| `last_delivery.state` | string: `pending`, `delivered`, `failed` | yes |  |
| `last_delivery.at` | string (date-time) | yes |  |
| `last_delivery.error` | string \| null | yes |  |
| `failed_last_24h` | integer | yes |  |

### EventDelivery

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `event_id` | string (uuid) | yes |  |
| `event_type` | string | yes | An EventType, or ping. |
| `state` | string: `pending`, `delivered`, `failed` | yes |  |
| `attempts` | integer | yes |  |
| `last_status_code` | integer \| null | yes |  |
| `last_error` | string \| null | yes | TIMEOUT, CONNECTION_FAILED, HTTP_<status>; permanent: NOT_A_MEMBER (the bot left before delivery: nothing was sent), MESSAGE_GONE, SUBSCRIPTION_DISABLED. |
| `created_at` | string (date-time) | yes |  |
| `finished_at` | string (date-time) \| null | yes |  |

### BotEvent

Body of an outbound event POST (not an endpoint of this server). Headers: X-Event-Id, X-Event-Type, X-Signature-Timestamp (unix seconds) and X-Signature: v1=<hex HMAC-SHA256 of 'v1:<timestamp>:<raw body>' with the subscription secret>. Reject timestamps more than 5 minutes off and compare signatures in constant time. Answer 2xx within 10 seconds; anything else is retried with backoff, 10 attempts in all, with the same id: de-duplicate by id. Order is not guaranteed. The body is built when it is sent: message fields show the message as it is then, and nothing is sent once the bot has left the conversation.

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes | Event id, the same on every retry. |
| `type` | string | yes | An EventType, or ping. |
| `created_at` | string (date-time) | yes |  |
| `bot_id` | string (uuid) | yes |  |
| `data` | object | yes | conversation {id, type} for every event but ping; message (as in the REST API, seen by the bot) for message.* and mention; message_id, user_id and emoji for reaction.*; user_id for member.*. |
| `data.conversation` | object |  |  |
| `data.conversation.id` | string (uuid) |  |  |
| `data.conversation.type` | string |  |  |
| `data.message` | [Message](#message) |  |  |
| `data.message_id` | string (uuid) |  |  |
| `data.user_id` | string (uuid) |  |  |
| `data.emoji` | string |  |  |

### BotScope

What a bot token may call. Routes not open to bots answer 403 BOT_FORBIDDEN; a token without the route's scope gets 403 SCOPE_REQUIRED with details.scope.

Type: string: `conversations:read`, `conversations:join`, `messages:read`, `messages:write`, `files:read`, `files:write`, `users:read`

### BotToken

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `scopes` | [BotScope](#botscope)[] | yes |  |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time) \| null | yes |  |
| `revoked_at` | string (date-time) \| null | yes |  |

### Bot

| Field | Type | Required | Description |
|---|---|---|---|
| `user` | [User](#user) | yes |  |
| `description` | string | yes |  |
| `created_by` | string (uuid) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `tokens` | [BotToken](#bottoken)[] | yes |  |

### CustomEmoji

A custom emoji. Written :name: in message text and reactions.

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes |  |
| `url` | string | yes | Same-origin image URL; changes when the image changes. |

### ServiceSecret

A stored secret is never returned; only whether it is set and, for long values, its last 4 characters.

| Field | Type | Required | Description |
|---|---|---|---|
| `set` | boolean | yes |  |
| `hint` | string \| null | yes |  |

### SMTPConfig

| Field | Type | Required | Description |
|---|---|---|---|
| `host` | string | yes |  |
| `port` | integer | yes |  |
| `username` | string | yes |  |
| `from` | string | yes |  |
| `tls` | string: `starttls`, `tls`, `none` | yes |  |

### SMTPInput

| Field | Type | Required | Description |
|---|---|---|---|
| `host` | string | yes |  |
| `port` | integer | yes |  |
| `username` | string |  |  |
| `password` | string |  | Omit to keep the stored password; empty string clears it. |
| `from` | string (email) | yes |  |
| `tls` | string: `starttls`, `tls`, `none` | yes |  |

### SMTPSettings

| Field | Type | Required | Description |
|---|---|---|---|
| `source` | string: `env`, `admin`, `none` | yes | env = SMTP_HOST is set and overrides the console |
| `editable` | boolean | yes |  |
| `config` | [SMTPConfig](#smtpconfig) \| null | yes |  |
| `secrets` | object | yes |  |
| `secrets.password` | [ServiceSecret](#servicesecret) | yes |  |
| `updated_at` | string (date-time) \| null | yes |  |
| `updated_by` | string (uuid) \| null | yes |  |
| `error` | string \| null | yes | Set when the stored settings cannot be decrypted (APP_ENCRYPTION_KEY changed). |

### S3BackendConfig

| Field | Type | Required | Description |
|---|---|---|---|
| `endpoint` | string | yes | Empty for AWS S3; e.g. https://cos.ap-chengdu.myqcloud.com or https://<account>.r2.cloudflarestorage.com |
| `region` | string | yes |  |
| `bucket` | string | yes |  |
| `prefix` | string | yes |  |
| `access_key_id` | string | yes |  |
| `force_path_style` | boolean | yes |  |
| `download_mode` | string: `redirect`, `proxy` | yes | redirect = browsers get a presigned bucket URL; proxy = the app streams the file |

### StorageBackendInput

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) |  | Test only: reuse this storage's stored secret when secret_access_key is omitted. |
| `name` | string | yes |  |
| `endpoint` | string |  |  |
| `region` | string | yes |  |
| `bucket` | string | yes |  |
| `prefix` | string |  |  |
| `access_key_id` | string | yes |  |
| `secret_access_key` | string |  | Required when creating; omit to keep the stored key. |
| `force_path_style` | boolean |  |  |
| `download_mode` | string: `redirect`, `proxy` |  |  |

### StorageBackend

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `driver` | string: `local`, `s3` | yes |  |
| `source` | string: `builtin`, `admin`, `env` | yes |  |
| `active` | boolean | yes | Receives new uploads. Exactly one storage is active. |
| `config` | [S3BackendConfig](#s3backendconfig) \| null | yes |  |
| `secrets` | object \| null | yes |  |
| `secrets.secret_access_key` | [ServiceSecret](#servicesecret) | yes |  |
| `files` | object | yes |  |
| `files.count` | integer (int64) | yes |  |
| `files.bytes` | integer (int64) | yes |  |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |
| `error` | string \| null | yes | Why the storage cannot be used right now (e.g. credentials cannot be decrypted). |

### StorageBackendList

| Field | Type | Required | Description |
|---|---|---|---|
| `editable` | boolean | yes | false when STORAGE_DRIVER=s3 is set in the environment |
| `items` | [StorageBackend](#storagebackend)[] | yes |  |

### OAuthError

RFC 6749 §5.2 error, used by the OAuth endpoints.

| Field | Type | Required | Description |
|---|---|---|---|
| `error` | string | yes |  |
| `error_description` | string |  |  |

### OAuthRedirect

| Field | Type | Required | Description |
|---|---|---|---|
| `redirect_to` | string | yes | Where the browser goes next (the AI app's redirect URI). |

### ProtectedResourceMetadata

| Field | Type | Required | Description |
|---|---|---|---|
| `resource` | string | yes |  |
| `authorization_servers` | string[] | yes |  |
| `scopes_supported` | string[] | yes |  |
| `bearer_methods_supported` | string[] | yes |  |

### AIClient

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `client_id` | string | yes |  |
| `kind` | string: `metadata`, `dynamic`, `registered` | yes | metadata: client_id is the URL of its metadata document; dynamic: registered through /oauth/register; registered: added by an owner. |
| `name` | string | yes | As the app names itself (not verified). |
| `host` | string \| null | yes | Host of the metadata document URL. |

### OAuthRequest

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `client` | [AIClient](#aiclient) | yes |  |
| `redirect_host` | string | yes |  |
| `localhost_only` | boolean | yes | The code goes to a program on this computer; any local program could claim this name. |
| `scopes_requested` | string[] | yes |  |
| `scopes_granted` | string[] | yes | What approving gives, capped by mcp_access. |
| `conversation_scope` | string: `all`, `public_only` | yes |  |

### AIAppGrant

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `client` | [AIClient](#aiclient) | yes |  |
| `scopes` | string[] | yes |  |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time) \| null | yes |  |
| `blocked` | boolean | yes |  |

### PersonalToken

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `scopes` | string[] | yes |  |
| `created_at` | string (date-time) | yes |  |
| `expires_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time) \| null | yes |  |

### AdminAIApp

Includes every field of [AIClient](#aiclient).

| Field | Type | Required | Description |
|---|---|---|---|
| `redirect_uris` | string[] | yes |  |
| `allowed` | boolean | yes | On the allowlist (always true for clients an owner added). |
| `blocked_at` | string (date-time) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time) \| null | yes |  |
| `users` | integer | yes | People with an active grant. |

### MCPCall

| Field | Type | Required | Description |
|---|---|---|---|
| `at` | string (date-time) | yes |  |
| `app` | string | yes | The AI app's name, or the personal token's name. |
| `personal_token` | boolean | yes |  |
| `tool` | string | yes |  |
| `result_count` | integer | yes |  |
| `error_code` | string \| null | yes |  |
| `conversation` | object \| null |  | Only in my own list. |
| `conversation.id` | string |  |  |
| `conversation.type` | string |  |  |
| `conversation.name` | string |  |  |
| `user` | object |  | Only in the admin list. |
| `user.id` | string (uuid) |  |  |
| `user.display_name` | string |  |  |

### WorkspaceMCP

MCP service: whether employees may connect AI apps, and what those apps can read. Shown on the privacy page.

| Field | Type | Required | Description |
|---|---|---|---|
| `access` | string: `off`, `read`, `read_write` | yes |  |
| `conversation_scope` | string: `all`, `public_only` | yes |  |
| `personal_tokens` | boolean | yes |  |
| `enabled_at` | string \| null | yes | When access last left off: members acknowledge the notice once after this. |
| `url` | string | yes | The MCP endpoint to give an AI app. |

### Error

Error envelope for every non-2xx JSON response.

| Field | Type | Required | Description |
|---|---|---|---|
| `error` | object | yes |  |
| `error.code` | string | yes | UPPER_SNAKE error code. Clients depend only on this value. |
| `error.message` | string | yes | English, for developers only. |
| `error.request_id` | string | yes | Same value as the X-Request-Id response header. |
| `error.details` | object |  | Optional, code specific (for example field, retry_after_s, reason, email). |

### User

User (brief). email and locale are present only for the user themself and for admins.

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `display_name` | string | yes |  |
| `title` | string | yes |  |
| `avatar_file_id` | string (uuid) \| null | yes |  |
| `timezone` | string | yes | IANA time zone name. |
| `status` | string: `active`, `deactivated` | yes |  |
| `kind` | string: `human`, `bot` | yes | bot for a bot account. |
| `role` | string: `owner`, `admin`, `member`, `guest` | yes |  |
| `dnd_active` | boolean | yes | Whether the user is in do-not-disturb right now (temporary or scheduled). |
| `custom_status` | [CustomStatus](#customstatus) \| null | yes | The user's custom status; null when none is set or it has expired. |
| `email` | string |  | Only returned to the user themself and to admins. |
| `locale` | string |  | Only returned with email. Empty string means: follow the browser. |

### SelfUser

User as seen by themself (or by an admin): email and locale always present.

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `display_name` | string | yes |  |
| `title` | string | yes |  |
| `avatar_file_id` | string (uuid) \| null | yes |  |
| `timezone` | string | yes | IANA time zone name. |
| `status` | string: `active`, `deactivated` | yes |  |
| `kind` | string: `human`, `bot` | yes | bot for a bot account. |
| `role` | string: `owner`, `admin`, `member`, `guest` | yes |  |
| `dnd_active` | boolean | yes | Whether the user is in do-not-disturb right now (temporary or scheduled). |
| `custom_status` | [CustomStatus](#customstatus) \| null | yes | The user's custom status; null when none is set or it has expired. |
| `email` | string | yes |  |
| `locale` | string | yes |  |

### MeUser

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `display_name` | string | yes |  |
| `title` | string | yes |  |
| `avatar_file_id` | string (uuid) \| null | yes |  |
| `timezone` | string | yes | IANA time zone name. |
| `status` | string: `active`, `deactivated` | yes |  |
| `kind` | string: `human`, `bot` | yes | bot for a bot account. |
| `role` | string: `owner`, `admin`, `member`, `guest` | yes |  |
| `dnd_active` | boolean | yes | Whether the user is in do-not-disturb right now (temporary or scheduled). |
| `custom_status` | [CustomStatus](#customstatus) \| null | yes | The user's custom status; null when none is set or it has expired. |
| `email` | string | yes |  |
| `locale` | string | yes |  |
| `must_change_password` | boolean | yes |  |

### AdminMember

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `display_name` | string | yes |  |
| `title` | string | yes |  |
| `avatar_file_id` | string (uuid) \| null | yes |  |
| `timezone` | string | yes | IANA time zone name. |
| `status` | string: `active`, `deactivated` | yes |  |
| `kind` | string: `human`, `bot` | yes | bot for a bot account. |
| `role` | string: `owner`, `admin`, `member`, `guest` | yes |  |
| `dnd_active` | boolean | yes | Whether the user is in do-not-disturb right now (temporary or scheduled). |
| `custom_status` | [CustomStatus](#customstatus) \| null | yes | The user's custom status; null when none is set or it has expired. |
| `email` | string | yes |  |
| `locale` | string | yes |  |
| `created_at` | string (date-time) | yes |  |
| `two_factor_enabled` | boolean | yes |  |
| `last_active_at` | string (date-time) \| null | yes | Latest session activity; null if the user never signed in. |

### SidebarSection

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `position` | integer (int64) | yes | 0-based order in the sidebar. |

### Draft

| Field | Type | Required | Description |
|---|---|---|---|
| `stream_id` | string (uuid) | yes |  |
| `conversation_id` | string (uuid) | yes |  |
| `root_message_id` | string (uuid) \| null | yes | Set for a thread's composer (equals stream_id). |
| `body` | string | yes |  |
| `updated_at` | string (date-time) | yes |  |

### CustomStatus

Custom status: an emoji and a short text shown next to the user's name. Clients hide it once expires_at has passed.

| Field | Type | Required | Description |
|---|---|---|---|
| `emoji` | string | yes | One emoji, or empty. |
| `text` | string | yes | At most 100 characters, or empty (never both empty). |
| `expires_at` | string (date-time) \| null | yes | When the status clears itself; null = until cleared. |

### DndSchedule

Stored as sent by the client (after validation).

| Field | Type | Required | Description |
|---|---|---|---|
| `enabled` | boolean |  |  |
| `days` | integer (int64)[] \| null |  | Weekdays 0 (Sunday) to 6; empty or null means every day. |
| `start` | string |  | HH:MM in the user's time zone. |
| `end` | string |  | HH:MM in the user's time zone. |

### Prefs

| Field | Type | Required | Description |
|---|---|---|---|
| `theme` | string \| null | yes | Theme id; null means the workspace default. |
| `mode` | string: `light`, `dark`, `system` | yes |  |
| `density` | string: `comfortable`, `compact` \| null | yes |  |
| `sidebar` | object \| null | yes | Free-form sidebar preferences (at most 2 KiB). |
| `notification_preview` | boolean | yes |  |
| `default_notify` | string: `all`, `mentions`, `none` | yes |  |
| `dnd_schedule` | [DndSchedule](#dndschedule) \| null | yes |  |
| `dnd_until` | string (date-time) \| null | yes |  |
| `keywords` | string[] | yes | Keyword alerts: a new message containing one of these notifies like a mention. At most 30, each 1-40 characters; trimmed and de-duplicated ignoring case. Whole words in space-separated scripts, anywhere in Chinese or Japanese text. |

### Workspace

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes |  |
| `logo_url` | string \| null | yes | Short-lived signed URL (relative, same origin); null without a logo. |
| `default_theme` | string \| null | yes |  |
| `default_density` | string | yes |  |
| `policies` | object | yes |  |
| `policies.group_dm_max_members` | integer (int64) | yes |  |
| `policies.max_upload_bytes` | integer (int64) | yes | Effective limit: the smaller of the setting and the server's UPLOAD_MAX_MB. |
| `policies.edit_window_s` | integer (int64) \| null | yes |  |
| `policies.delete_window_s` | integer (int64) \| null | yes |  |
| `policies.mention_all_scope` | string | yes |  |
| `policies.mention_confirm_threshold` | integer (int64) | yes |  |
| `policies.can_create_channels` | string | yes |  |
| `policies.notification_preview` | string | yes |  |
| `policies.allow_forwarding` | boolean | yes |  |
| `policies.retention_days` | integer \| null | yes | Workspace message retention in force (null = forever); channels may differ (GET /conversations/{id}). |
| `compliance_notice` | string \| null | yes | Always null in V1.0 (reserved). |
| `privacy_notice_url` | string \| null | yes | Where the organization publishes its full privacy notice; the app links to it from its privacy page. null = not set. |
| `modules` | string[] | yes | Optional modules compiled into this server, by name. Clients show a module's features only when it is listed; each module may add its own fields to this object. |
| `mcp` | [WorkspaceMCP](#workspacemcp) | yes |  |

### PublicWorkspace

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes |  |
| `logo_url` | string \| null | yes |  |
| `auth_methods` | string[] | yes | Only ["password"] in V1.0. |
| `join_by_domain` | boolean | yes | join_by_domain is on and email is configured. |

### Conversation

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `type` | string: `public_channel`, `private_channel`, `dm`, `group_dm` | yes |  |
| `name` | string \| null | yes | Channels only; null for dm and group_dm. |
| `topic` | string | yes |  |
| `description` | string | yes |  |
| `is_default` | boolean | yes |  |
| `archived_at` | string (date-time) \| null | yes |  |
| `member_count` | integer (int64) | yes |  |
| `created_by` | string (uuid) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `last_seq` | integer (int64) | yes |  |
| `event_version` | integer (int64) | yes |  |
| `change_seq` | integer (int64) | yes |  |
| `last_message_at` | string (date-time) \| null | yes |  |
| `retention_through_seq` | integer (int64) | yes | Visible floor: messages with seq at or below it were removed by the retention policy. Drop cached copies; they are never returned again. |
| `participant_ids` | string (uuid)[] |  | dm and group_dm only (in responses that include it): up to 8 member ids. |

### ChannelMetadata

Metadata-only view of a private channel for admins (never content or members).

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `type` | string: `public_channel`, `private_channel`, `dm`, `group_dm` | yes |  |
| `name` | string \| null | yes | Channels only; null for dm and group_dm. |
| `member_count` | integer (int64) | yes |  |
| `created_by` | string (uuid) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `archived_at` | string (date-time) \| null | yes |  |

### AdminChannel

Public channels: the full Conversation. Private channels: only the ChannelMetadata fields.

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `type` | string: `public_channel`, `private_channel`, `dm`, `group_dm` | yes |  |
| `name` | string \| null | yes | Channels only; null for dm and group_dm. |
| `topic` | string |  |  |
| `description` | string |  |  |
| `is_default` | boolean |  |  |
| `archived_at` | string (date-time) \| null | yes |  |
| `member_count` | integer (int64) | yes |  |
| `created_by` | string (uuid) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `last_seq` | integer (int64) |  |  |
| `event_version` | integer (int64) |  |  |
| `change_seq` | integer (int64) |  |  |
| `last_message_at` | string (date-time) \| null |  |  |
| `retention_through_seq` | integer (int64) |  |  |

### ConversationRef

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `type` | string: `public_channel`, `private_channel`, `dm`, `group_dm` | yes |  |
| `name` | string \| null | yes |  |

### Membership

| Field | Type | Required | Description |
|---|---|---|---|
| `section_id` | string (uuid) \| null | yes | My sidebar section for this conversation; null = the built-in group. |
| `role` | string: `member`, `manager` | yes |  |
| `joined_at` | string (date-time) | yes |  |
| `left_at` | string (date-time) \| null | yes | Set when the user left or was removed (a tombstone in sync). |
| `last_read_seq` | integer (int64) | yes |  |
| `notify_level` | string: `default`, `all`, `mentions`, `none` | yes |  |
| `muted` | boolean | yes |  |
| `starred` | boolean | yes |  |
| `hidden` | boolean | yes |  |
| `activated_at` | string (date-time) | yes |  |
| `unread_count` | integer (int64) | yes | Capped at 100 (100 means 99+). 0 for former members. |
| `mention_count` | integer (int64) | yes | Capped at 100. 0 for former members. |

### RetentionPolicy

| Field | Type | Required | Description |
|---|---|---|---|
| `keep_days` | integer \| null | yes | null keeps messages forever. |
| `inherit` | boolean |  | Channel policies only: true = follows the workspace policy. |
| `effective_at` | string (date-time) \| null | yes | When this value applies; null when never set. |
| `pending` | boolean | yes | A shortening change waiting for effective_at; previous applies until then. |
| `previous` | object \| null | yes | The value in force until effective_at (only while pending). |
| `previous.keep_days` | integer \| null | yes |  |
| `previous.inherit` | boolean |  |  |
| `updated_by` | string (uuid) \| null | yes |  |
| `updated_at` | string (date-time) \| null | yes |  |

### RetentionSettings

| Field | Type | Required | Description |
|---|---|---|---|
| `workspace` | [RetentionPolicy](#retentionpolicy) | yes |  |
| `conversations` | object[] | yes |  |
| `conversations[].conversation` | [ConversationRef](#conversationref) | yes |  |
| `conversations[].policy` | [RetentionPolicy](#retentionpolicy) | yes |  |
| `grace_s` | integer | yes | Delay before a shortening change applies. |
| `max_days` | integer | yes |  |

### ConversationRetention

How long this conversation keeps messages, shown to its members.

| Field | Type | Required | Description |
|---|---|---|---|
| `keep_days` | integer \| null | yes | null keeps messages forever. |
| `source` | string: `workspace`, `conversation` | yes |  |
| `upcoming` | object \| null | yes | A shorter value that applies at effective_at. |
| `upcoming.keep_days` | integer | yes |  |
| `upcoming.effective_at` | string (date-time) | yes |  |

### ConversationWithMembership

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |
| `membership` | [Membership](#membership) \| null | yes | null when the caller never was a member (public channels). A former member gets the row with left_at set. |
| `retention` | [ConversationRetention](#conversationretention) |  | GET /conversations/{id} only. |

### BrowseItem

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |
| `is_member` | boolean | yes |  |

### MessageFile

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `mime` | string | yes |  |
| `size_bytes` | integer (int64) | yes |  |
| `width` | integer (int64) \| null | yes |  |
| `height` | integer (int64) \| null | yes |  |
| `has_thumb` | boolean | yes |  |

### ConversationFile

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `mime` | string | yes |  |
| `size_bytes` | integer (int64) | yes |  |
| `width` | integer (int64) \| null | yes |  |
| `height` | integer (int64) \| null | yes |  |
| `has_thumb` | boolean | yes |  |
| `message_id` | string (uuid) | yes |  |

### ReactionSummary

| Field | Type | Required | Description |
|---|---|---|---|
| `emoji` | string | yes |  |
| `count` | integer (int64) | yes |  |
| `me` | boolean | yes | Whether the caller reacted with this emoji. |

### Mentions

| Field | Type | Required | Description |
|---|---|---|---|
| `user_ids` | string (uuid)[] | yes |  |
| `channel` | boolean | yes |  |
| `here` | boolean | yes |  |

### ThreadSummary

| Field | Type | Required | Description |
|---|---|---|---|
| `reply_count` | integer (int64) | yes |  |
| `last_reply_at` | string (date-time) \| null | yes |  |
| `participant_ids` | string (uuid)[] | yes | Up to 3 most recent repliers. |
| `following` | boolean | yes | Whether the caller follows the thread. |

### Integration

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `display_name` | string | yes |  |
| `avatar_file_id` | string (uuid) \| null | yes |  |

### ForwardSnapshot

A forwarded message: a snapshot of the original taken when it was forwarded. It does not follow later edits. The forward's own body is the forwarder's comment and its files are the original's attachments, now part of the target conversation. When the original is deleted only message_id and deleted=true remain and the files are removed.

| Field | Type | Required | Description |
|---|---|---|---|
| `message_id` | string (uuid) | yes | The original message. |
| `deleted` | boolean | yes | true once the original was deleted: show 'original deleted' and nothing else. |
| `conversation_id` | string (uuid) |  | Where the original was posted. Clients link to it only when the viewer can open that conversation. |
| `conversation_type` | string: `public_channel`, `private_channel`, `dm`, `group_dm` |  |  |
| `conversation_name` | string \| null |  | Public channels only; null for anything private. |
| `stream_id` | string (uuid) |  |  |
| `seq` | integer (int64) |  |  |
| `sender_id` | string (uuid) \| null |  |  |
| `sender_kind` | string: `user`, `integration`, `system` |  |  |
| `sender_name` | string \| null |  | Integration display name; null for users (clients look the user up). |
| `body` | string |  | The original text (Markdown subset). |
| `created_at` | string (date-time) |  |  |

### Message

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `conversation_id` | string (uuid) | yes |  |
| `stream_id` | string (uuid) | yes | Conversation id for top-level messages; root message id for thread replies. |
| `seq` | integer (int64) | yes |  |
| `kind` | string: `text`, `system` | yes |  |
| `sender_id` | string (uuid) \| null | yes |  |
| `sender_kind` | string: `user`, `integration`, `system` | yes |  |
| `body` | string | yes | Markdown subset; empty string once deleted. |
| `meta` | object | yes | System message parameters; broadcast copies carry thread_root_id; forwards carry forward; link_previews is added by the server a moment after a message with links is sent or edited (message.updated). |
| `meta.forward` | [ForwardSnapshot](#forwardsnapshot) |  |  |
| `meta.link_previews` | [LinkPreview](#linkpreview)[] |  |  |
| `broadcast_of` | string (uuid) \| null | yes | Set on the channel copy of a thread reply sent with also_to_channel. |
| `pinned` | boolean | yes |  |
| `edited_at` | string (date-time) \| null | yes |  |
| `deleted_at` | string (date-time) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `files` | [MessageFile](#messagefile)[] | yes |  |
| `reactions` | [ReactionSummary](#reactionsummary)[] | yes |  |
| `mentions` | [Mentions](#mentions) | yes |  |
| `thread` | [ThreadSummary](#threadsummary) \| null | yes | Thread summary when the message is a thread root, else null. |
| `integration` | [Integration](#integration) \| null |  | Present only when sender_kind is integration. |
| `client_msg_no` | string |  | Present only for the sender's own messages. |

### LinkPreview

Text preview of a link in the message body, fetched by the server. Plain text, not Markdown; no images.

| Field | Type | Required | Description |
|---|---|---|---|
| `url` | string | yes | The link as written in the body. |
| `title` | string | yes |  |
| `description` | string | yes |  |
| `site_name` | string | yes | og:site_name, else the host name. |

### PinnedMessage

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `conversation_id` | string (uuid) | yes |  |
| `stream_id` | string (uuid) | yes | Conversation id for top-level messages; root message id for thread replies. |
| `seq` | integer (int64) | yes |  |
| `kind` | string: `text`, `system` | yes |  |
| `sender_id` | string (uuid) \| null | yes |  |
| `sender_kind` | string: `user`, `integration`, `system` | yes |  |
| `body` | string | yes | Markdown subset; empty string once deleted. |
| `meta` | object | yes | System message parameters; broadcast copies carry thread_root_id; forwards carry forward; link_previews is added by the server a moment after a message with links is sent or edited (message.updated). |
| `meta.forward` | [ForwardSnapshot](#forwardsnapshot) |  |  |
| `meta.link_previews` | [LinkPreview](#linkpreview)[] |  |  |
| `broadcast_of` | string (uuid) \| null | yes | Set on the channel copy of a thread reply sent with also_to_channel. |
| `pinned` | boolean | yes |  |
| `edited_at` | string (date-time) \| null | yes |  |
| `deleted_at` | string (date-time) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `files` | [MessageFile](#messagefile)[] | yes |  |
| `reactions` | [ReactionSummary](#reactionsummary)[] | yes |  |
| `mentions` | [Mentions](#mentions) | yes |  |
| `thread` | [ThreadSummary](#threadsummary) \| null | yes | Thread summary when the message is a thread root, else null. |
| `integration` | [Integration](#integration) \| null |  | Present only when sender_kind is integration. |
| `client_msg_no` | string |  | Present only for the sender's own messages. |
| `pinned_by` | string (uuid) | yes |  |
| `pinned_at` | string (date-time) | yes |  |

### StreamState

| Field | Type | Required | Description |
|---|---|---|---|
| `last_seq` | integer (int64) | yes |  |
| `event_version` | integer (int64) | yes |  |
| `retention_through_seq` | integer (int64) |  | History and events only: the stream's visible floor (see Conversation). |

### History

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | [Message](#message)[] | yes | Always ascending by seq; deleted messages are kept as placeholders. |
| `stream` | [StreamState](#streamstate) | yes |  |
| `has_more` | boolean |  | Absent when around_seq is used. |
| `has_more_before` | boolean |  | Only with around_seq. |
| `has_more_after` | boolean |  | Only with around_seq. |

### StreamEvents

| Field | Type | Required | Description |
|---|---|---|---|
| `items` | object[] | yes |  |
| `items[].message_id` | string (uuid) | yes |  |
| `items[].version` | integer (int64) | yes | Highest event version of this message in the range. |
| `items[].kinds` | string: `edited`, `deleted`, `reactions`, `thread_summary`, `pinned`, `unpinned`, `link_previews`[] | yes |  |
| `items[].message` | [Message](#message) | yes |  |
| `next_version` | integer (int64) | yes |  |
| `done` | boolean | yes | Stop only when done is true; an empty page is not the end. |
| `stream` | [StreamState](#streamstate) | yes |  |

### SendMessageResponse

| Field | Type | Required | Description |
|---|---|---|---|
| `message` | [Message](#message) | yes |  |
| `stream` | [StreamState](#streamstate) | yes |  |

### MessageResponse

| Field | Type | Required | Description |
|---|---|---|---|
| `message` | [Message](#message) | yes |  |

### ThreadState

| Field | Type | Required | Description |
|---|---|---|---|
| `reply_count` | integer (int64) | yes |  |
| `last_reply_at` | string (date-time) \| null | yes |  |
| `last_seq` | integer (int64) | yes |  |
| `event_version` | integer (int64) | yes |  |
| `retention_through_seq` | integer (int64) | yes | Visible floor of the thread's replies (see Conversation). |

### ThreadMembership

| Field | Type | Required | Description |
|---|---|---|---|
| `following` | boolean | yes |  |
| `participated` | boolean | yes |  |
| `last_read_seq` | integer (int64) | yes |  |
| `unread_count` | integer (int64) | yes | Capped at 100. |

### ThreadItem

| Field | Type | Required | Description |
|---|---|---|---|
| `root_message` | [Message](#message) | yes |  |
| `conversation_id` | string (uuid) | yes |  |
| `thread` | [ThreadState](#threadstate) | yes |  |
| `membership` | [ThreadMembership](#threadmembership) | yes |  |
| `change_seq` | integer (int64) |  | Only in GET /sync/threads. |

### MentionItem

| Field | Type | Required | Description |
|---|---|---|---|
| `message` | [Message](#message) | yes |  |
| `conversation` | [ConversationRef](#conversationref) | yes |  |
| `root_message_id` | string (uuid) \| null | yes | Thread root for thread replies, else null. |

### SavedItem

| Field | Type | Required | Description |
|---|---|---|---|
| `message_id` | string (uuid) | yes |  |
| `saved_at` | string (date-time) | yes |  |
| `remind_at` | string (date-time) \| null | yes | When to remind; null when there is no reminder. Cleared when the item is done, or when the reminder is cancelled because the message was deleted or became unreadable. |
| `reminded_at` | string (date-time) \| null | yes | When the reminder went off; null before that. Clients count items with reminded_at set as due. |
| `done_at` | string (date-time) \| null | yes | Set when marked done; null while in progress. |
| `message` | [Message](#message) \| null | yes | Null when unavailable is set. |
| `conversation` | [ConversationRef](#conversationref) \| null | yes | Null when unavailable is no_access. |
| `root_message_id` | string (uuid) \| null | yes | Thread root for thread replies, else null. |
| `unavailable` | string: `deleted`, `no_access` \| null | yes | deleted: the message was deleted. no_access: the caller can no longer read its conversation (nothing else about it is returned). Null when the message is shown. |

### SyncConversationItem

After the user leaves or is removed (membership.left_at set), the conversation is reported once, when that happens, and not for its later changes. Unless it is a public channel, conversation then carries only id, type and created_at; the other fields are empty, so a former member learns nothing of its current state. Drop the conversation by id.

| Field | Type | Required | Description |
|---|---|---|---|
| `conversation` | [Conversation](#conversation) | yes |  |
| `membership` | [Membership](#membership) | yes |  |
| `last_message` | [Message](#message) \| null | yes | Latest top-level message (may be a deleted placeholder); null when there is none or the user left. |
| `change_seq` | integer (int64) | yes |  |

### Webhook

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `conversation_id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `display_name` | string | yes |  |
| `avatar_file_id` | string (uuid) \| null | yes |  |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time) \| null | yes |  |
| `revoked_at` | string (date-time) \| null | yes |  |
| `created_by` | string (uuid) |  | Only in admin views (GET /admin/webhooks, and PATCH/rotate when the caller is an admin). |

### Invite

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string (uuid) | yes |  |
| `email` | string \| null | yes |  |
| `role` | string: `member`, `admin`, `guest` | yes |  |
| `created_by` | string (uuid) | yes |  |
| `expires_at` | string (date-time) | yes |  |
| `max_uses` | integer (int64) | yes |  |
| `use_count` | integer (int64) | yes |  |
| `revoked_at` | string (date-time) \| null | yes |  |

### PasswordPolicy

| Field | Type | Required | Description |
|---|---|---|---|
| `min_length` | integer (int64) | yes |  |
| `require_mixed_case` | boolean | yes |  |
| `require_digit` | boolean | yes |  |
| `require_symbol` | boolean | yes |  |

### WorkspaceSettings

| Field | Type | Required | Description |
|---|---|---|---|
| `name` | string | yes |  |
| `logo_file_id` | string (uuid) \| null | yes |  |
| `allowed_email_domains` | string[] \| null | yes | Owner only. |
| `join_by_domain` | boolean | yes | Owner only. |
| `invite_policy` | string: `admins`, `members` | yes | Owner only. |
| `channel_invite_scope` | string: `members`, `managers` | yes |  |
| `can_create_channels` | string: `everyone`, `admins` | yes |  |
| `mention_all_scope` | string: `everyone`, `managers`, `admins` | yes |  |
| `mention_confirm_threshold` | integer (int64) | yes |  |
| `edit_window_s` | integer (int64) \| null | yes | null means no limit. |
| `delete_window_s` | integer (int64) \| null | yes | null means no limit. |
| `max_upload_bytes` | integer (int64) | yes |  |
| `group_dm_max_members` | integer (int64) | yes |  |
| `default_theme` | string \| null | yes |  |
| `default_density` | string: `comfortable`, `compact` | yes |  |
| `webhook_creators` | string: `admins`, `members` | yes |  |
| `notification_preview` | string: `allow`, `hidden` | yes |  |
| `allow_forwarding` | boolean | yes |  |
| `link_previews` | boolean | yes |  |
| `guest_accounts` | boolean | yes |  |
| `privacy_notice_url` | string \| null | yes |  |
| `mcp_access` | string: `off`, `read`, `read_write` | yes | Owner only. |
| `mcp_conversation_scope` | string: `all`, `public_only` | yes | Owner only. |
| `mcp_client_registration` | string: `open`, `allowlist` | yes | Owner only. |
| `mcp_personal_tokens` | boolean | yes | Owner only. |
| `mcp_enabled_at` | string \| null | yes | Read only: when mcp_access last left off. |

### SecuritySettings

| Field | Type | Required | Description |
|---|---|---|---|
| `require_2fa` | string: `off`, `admins`, `all` | yes |  |
| `session_ttl_s` | integer (int64) | yes |  |
| `password_policy` | [PasswordPolicy](#passwordpolicy) | yes |  |

### LoginSuccess

| Field | Type | Required | Description |
|---|---|---|---|
| `user` | [SelfUser](#selfuser) | yes |  |
| `must_change_password` | boolean | yes |  |
| `csrf_token` | string | yes | Send as X-CSRF-Token on unsafe requests made with the session cookie. |
| `token` | string |  | Bearer session token; only for client=mobile (web and desktop get cookies instead). |

### TotpChallenge

| Field | Type | Required | Description |
|---|---|---|---|
| `status` | string: `totp_required` | yes |  |
| `challenge` | string | yes | Valid for 5 minutes; send to POST /api/v1/auth/login/totp. |

### AuditEntry

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | integer (int64) | yes |  |
| `at` | string (date-time) | yes |  |
| `actor_id` | string (uuid) \| null | yes |  |
| `actor_kind` | string | yes |  |
| `action` | string | yes |  |
| `target_type` | string \| null | yes |  |
| `target_id` | string \| null | yes |  |
| `result` | string | yes |  |
| `ip_masked` | string \| null | yes |  |
| `details` | object \| null | yes | Action-specific details stored with the entry. |
