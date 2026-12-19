# Contract scenarios

Language-neutral descriptions of how a client and the server talk during sync, reconnect and
multi-device use. The same files are meant to be run by every implementation:

| Runner | Where | Against |
|---|---|---|
| Go | `server/internal/api/scenario_test.go` | the real server and a real PostgreSQL (runs in `make ci`) |
| TypeScript SDK | not yet: planned to replay the same files against the SDK's fake transport | `packages/client-sdk` |
| Other client SDKs | each SDK replays the same files in its own test suite | — |

Each scenario is one JSON file. The files are run in name order; every scenario creates its own
users and conversations, so they do not depend on each other.

## File format

```json
{
  "name": "01-send-receive",
  "description": "What the scenario proves.",
  "actors": ["alice", "bob"],
  "devices": { "alice.web": "alice", "alice.phone": "alice", "bob.web": "bob" },
  "steps": [ { "op": "...", ... } ]
}
```

- `actors` are users, created fresh with the `member` role.
- `devices` map a device name to an actor. Each device is its own signed-in session (its own
  token and its own WebSocket), so two devices of one actor behave like a laptop and a phone.
- `steps` run in order. The first failing step fails the scenario.

### Values and references

- `"$name"` is a value saved by an earlier step with `"save": "name"`; `"$name.a.b"` reads a
  field from it. An actor name (`"$alice"`) is that user's ID.
- `match` objects map dotted paths to expected values, e.g.
  `{ "message.seq": 1, "message.id": "$m1.message.id" }`. Only the listed paths are compared,
  so extra fields never break a scenario.

### Operations

| `op` | Fields | What the runner does |
|---|---|---|
| `create_conversation` | `by` (device), `type`, `members` (actors), `save` | `POST /api/v1/conversations`; saves the conversation ID |
| `connect` | `device` | Opens `/ws` with the device's token and requires `hello` as the first frame. Frames received after that are buffered for `expect_event` |
| `disconnect` | `device` | Closes the socket. Events pushed while disconnected are lost, as on a real network drop |
| `send` | `device`, `conversation`, `body`, `client_msg_no`, `expect`, `save` | `POST /api/v1/conversations/{id}/messages` (default `expect.status` 201); saves the response body |
| `forward` | `device`, `message`, `conversation`, `client_msg_no`, `comment`, `confirm_private`, `expect`, `save` | `POST /api/v1/messages/{id}/forward` (default `expect.status` 201); saves the response body |
| `delete` | `device`, `message` | `DELETE /api/v1/messages/{id}` (default `expect.status` 204) |
| `edit` | `device`, `message`, `body` | `PATCH /api/v1/messages/{id}` |
| `read` | `device`, `conversation`, `last_read_seq` | `POST /api/v1/conversations/{id}/read` |
| `messages` | `device`, `conversation`, `query`, `expect.seqs`, `expect.has_more`, `save` | `GET /api/v1/conversations/{id}/messages?<query>`; compares the `seq` of each returned item, in order |
| `events` | `device`, `conversation`, `after_version`, `expect.done`, `expect.match_any` | `GET /api/v1/conversations/{id}/events`; `match_any` must match at least one item |
| `sync_conversations` | `device`, `cursor`, `limit`, `expect.includes`, `expect.excludes`, `expect.min_pages`, `save` | Calls `GET /api/v1/sync/conversations` with each `next_cursor` **until `done=true`**: an empty page is not the end. `includes` maps conversation IDs to `match` objects checked against the last item returned for that conversation; `excludes` lists conversations that must not be returned. Saves the last page (its `next_cursor` is the cursor to keep) |
| `expect_event` | `device`, `type`, `match`, `within_ms` (default 3000) | Waits for a buffered frame of that `type` matching `match` and consumes it. Frames of other types are ignored |
| `expect_no_event` | `device`, `type`, `match`, `within_ms` | Waits `within_ms` and fails if such a frame arrived |
| `age` | `messages` (IDs), `days` | Test-only: makes the messages look `days` old (the Go runner updates `created_at`; an SDK runner moves its fake clock or fake data) |
| `retention_sweep` | `conversation`, `keep_days` | The owner gives the conversation its own retention policy, effective at once, and the retention sweep runs (M15-01) |

`expect` on HTTP steps may also contain `status`, `header` (exact values) and `match` (on the
response body).

## The scenarios and their expected event sequences

| File | Expected sequence |
|---|---|
| `01-send-receive` | alice sends → REST `201` with `seq=1` → `message.created` (seq 1) on bob's device **and** on alice's other device; bob replies → alice's phone gets `message.created` seq 2; history from `after_seq=0` is `[1, 2]`, `has_more=false` |
| `02-reconnect-catch-up` | bob receives seq 1, disconnects; alice sends seq 2 and 3 and edits seq 1; bob reconnects → `hello` and **no** replayed `message.created`; `sync/conversations` from 0 shows `last_seq=3`; `messages?after_seq=1` → `[2, 3]`; `events?after_version=<before>` → `done=true` and contains the edited message |
| `03-seq-gap` | bob connects after seq 1–4 exist and receives seq 5 live → fetches only the gap `after_seq=1&before_seq=5` → `[2, 3, 4]` |
| `04-idempotent-resend` | first send → `201`, one `message.created`; resend with the same `client_msg_no` → `200`, `Idempotent-Replay: true`, same ID and seq, **no** second `message.created`; history is `[1]` |
| `05-sync-pagination` | three conversations, `limit=1` → at least three pages, loop ends only on `done=true`, all three returned; after a new message in one of them, sync from the saved cursor returns only that one, with `last_seq=1` |
| `06-fresh-install` | a new device of bob (empty local store) syncs from cursor 0 → the conversation with `last_seq=2` and bob's `last_read_seq=1`; `messages?after_seq=0` → `[1, 2]` |
| `07-multi-device-read` | bob reads up to seq 2 on the web → bob's phone gets `read.updated` (`last_read_seq=2`, `unread_count=0`); alice gets **no** `read.updated` |
| `08-forward` | forward from a private channel without `confirm_private` → `409 FORWARD_CONFIRM_REQUIRED`; with it → `201` and carol (only in the target) gets `message.created` with `meta.forward` holding the original's text; alice deletes the original → carol gets `message.updated` with `meta.forward.deleted=true` and the comment kept; `events?after_version=0` contains the cleared forward |

## Adding a scenario

1. Add `NN-name.json` here and describe its expected sequence in the table above.
2. Run `make ci` (or `go test ./internal/api -run TestContractScenarios` with
   `TEST_DATABASE_URL` set). A new `op` needs support in every runner first.
