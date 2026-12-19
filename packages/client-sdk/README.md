# client-sdk

Small TypeScript SDK for the web client: a typed REST client, a WebSocket transport, and a sync engine with an in-memory store. No runtime dependencies. Local storage is memory only (no IndexedDB yet).

```ts
const api = new Api();                                   // cookie session + CSRF header handled for you
const client = new RealtimeClient({
  api, selfUserId: me.id,
  createTransport: () => new WebSocketTransport({ url: wsUrl(location) }),
});
client.start();                                          // connecting -> syncing -> ready
client.store.subscribe(() => render(client.store.getState()));
await client.loadLatest(conversationId);                 // newest page of a conversation
client.sendMessage({ conversationId, body: 'hello' });   // optimistic, retry-safe
```

## Layout

| File | Purpose |
|---|---|
| `src/api.ts`, `src/http.ts`, `src/errors.ts` | One method per endpoint in `packages/protocol/openapi.yaml`; CSRF header on writes; `Idempotency-Key` on creates; typed errors (`AuthError`, `NotFoundError`, `ConflictError`, `RateLimitError`, `NetworkError`, ...) that carry the API `code`. |
| `src/transport.ts` | `Transport` interface plus a browser WebSocket implementation (JSON text frames only). A fake implements the same interface in tests. |
| `src/store.ts` | A tiny observable store (immutable state, `subscribe`, `getState`). |
| `src/client.ts` | Connection state machine, sync, de-duplication, gap fetch, sending. |

## Sync rules

1. `connecting` -> hello frame -> `syncing` -> `ready`. Realtime frames received before `ready` are buffered and replayed after the sync.
2. `GET /sync/conversations` and `GET /sync/threads` are followed page by page and finish only on `done=true`; an empty page is not the end.
3. Cached streams are caught up: messages after the local max seq, then edits/reactions/deletes by `event_version`. Conversations that were never opened are not fetched.
4. Messages are de-duplicated by `(stream_id, seq)`; updates by `(stream_id, event_version)`. A seq jump fetches only the missing range (`after_seq` + `before_seq`); an event_version jump pulls the events.
5. `notify` frames are the only source of notifications. Messages fetched by sync or gap fill never emit anything.
6. Reconnect uses exponential backoff with jitter; close code 4401 stops and emits `sessionExpired`.

## Design

- A connection status machine that includes a distinct "syncing" step between connected and ready.
- Per-conversation monotonically increasing `seq`, de-duplication by seq, and range pulls to fill gaps.
- Application-level ping/pong with a pong timeout that forces a reconnect.
- Sync paging that ends on an explicit flag, not on a short page.
- A layered split: connection, conversation sync, message sync, local store.

Deliberately left out: plugin/provider hooks, a local SQL database, receipts, reminders, custom binary framing.

## Common sync pitfalls this SDK avoids

| Problem | What this SDK does | Test |
|---|---|---|
| Only one global listener callback; forgetting to call `complete` leaves the app stuck in "syncing". | `Emitter` supports any number of independent listeners; a throwing listener cannot block the others. The sync is a promise with a timeout and `try/finally`: it can only end as ready, or as an error followed by a reconnect. | "a hung sync times out and reconnects", "any number of listeners..." |
| Inconsistent payload encoding. | Only JSON text frames and JSON bodies. No second encoding layer; non-JSON frames are ignored. | transport and http tests |
| Requesting seq = -1 when the local store is empty. | An empty cache loads the newest page with no `after_seq`; any explicit `after_seq` is clamped to `>= 0`. | "local-empty boundary" group |
| Messages re-delivered by sync treated as new and shown as notifications. | Notifications come only from server `notify` frames; sync and gap fill never emit them. Unread counters are bumped only for seq beyond what the last sync counted, so a replayed event does not double count. | "notifications" group, "unread counters" |

## Tests

`pnpm --filter @app/client-sdk test` runs against a fake transport and an in-memory fake of the sync and message endpoints (`test/fake.ts`, test-only).
