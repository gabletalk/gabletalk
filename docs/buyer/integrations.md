# Integrations

Four ways to connect other systems. All of them work with services on your own network; nothing goes
through us.

| You want to | Use | Set up in |
|---|---|---|
| Post messages into a channel from a script or another system (build results, alerts) | Incoming webhook | **Admin → Webhooks** |
| Read and write messages as a bot account | Bot token | **Admin → Bots** |
| Be told when something happens in the conversations a bot belongs to | Event subscription | **Admin → Bots → Events** |
| Let people run `/something` that calls your service | Slash command | **Admin → Bots → Slash commands** |

Every endpoint, field and error is listed in the [API reference](api-reference.md).
[`examples/bot`](../../examples/bot) is a small working bot (Node.js, no dependencies) that uses bot
tokens, event subscriptions and slash commands, with tests.

## Incoming webhooks

An administrator creates a webhook for one channel in **Admin → Webhooks** and gets a URL that contains
its secret token. Whoever has the URL can post into that channel, so treat it like a password. If it
leaks, rotate or revoke it on the same page.

By default only administrators create webhooks. With **Admin → Workspace settings → Who can create
webhooks** set to members, channel managers can also create them for their channels, through the API
(`POST /api/v1/webhooks`). Webhooks post into channels only, not into direct messages.

Post a message:

```sh
curl -X POST 'https://chat.example.com/hooks/<token>' \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: build-1842' \
  -d '{"text": "Build **#1842** passed on `main`"}'
```

```json
{"message_id":"01a27e8d-b6c1-7c6b-8898-9461fbb03da2","seq":1}
```

- The answer is `201` for a new message. Sending the same `Idempotency-Key` again answers `200` with
  the same message instead of posting twice, so retries are safe.
- `text` supports the same formatting as messages (bold, code, links, lists). Mentions are not
  parsed: a webhook cannot notify people with `@name`.
- The message appears under the webhook's display name. A webhook posts on behalf of the person who
  created it: while that person is deactivated or has left the private channel, the URL answers `404`.
- Limits: 120 messages per minute per webhook, text up to 20,000 characters.
- Every call is recorded; administrators see the recent calls of each webhook.

## Bots

A bot is an account of its own, shown with a bot label. An administrator creates it in
**Admin → Bots** and issues it one or more tokens. Each token gets **scopes** that limit what it may
do:

| Scope | Allows |
|---|---|
| `conversations:read` | reading conversations, their members, and the list of conversations the bot belongs to |
| `conversations:join` | joining and leaving public channels |
| `messages:read` | reading messages, threads and reactions |
| `messages:write` | posting messages and thread replies, editing and deleting them, adding and removing reactions |
| `files:read`, `files:write` | downloading and uploading files |
| `users:read` | reading member profiles, presence and custom emoji |

Everything else, including the admin API, is closed to bots.

The token (`bot_…`) is shown once. Send it as `Authorization: Bearer bot_…`:

```sh
curl -X POST "https://chat.example.com/api/v1/conversations/<conversation id>/messages" \
  -H "Authorization: Bearer bot_..." \
  -H 'Content-Type: application/json' \
  -d '{"body": "Notes: https://example.com/1.1", "client_msg_no": "release-1.1"}'
```

A bot sees only the conversations it has been added to, like any member. Add it to a channel from the
channel's member list. A token with `conversations:read` and `messages:read` can also open the WebSocket
(`/ws`) and receive the events of those conversations live, without running a server of its own.

Deactivating the bot in **Admin → Bots** revokes all its tokens at once and stops its event
subscriptions and slash commands. Its messages stay.

## Event subscriptions

The server POSTs an event to your URL when something happens in a conversation the bot belongs to:
`message.created`, `message.updated`, `message.deleted`, `reaction.added`, `reaction.removed`,
`member.joined`, `member.left`, or `mention` (someone mentioned the bot).

- The signing secret (`whsec_…`) is shown once, when you create the subscription.
- Each request carries `X-Event-Id`, `X-Event-Type`, `X-Signature-Timestamp` (Unix seconds) and
  `X-Signature: v1=<hex>`, where `<hex>` is HMAC-SHA256 of `v1:<timestamp>:<raw body>` with the secret.
  Reject requests whose timestamp is more than 5 minutes away from your clock, and compare signatures in
  constant time. `examples/bot/bot.mjs` shows how.
- Answer with any `2xx` within 10 seconds. Anything else is retried with increasing delays, 10 attempts
  in all, with the same event id: ignore ids you have already handled. Order is not guaranteed.
- Redirects are not followed.
- The event describes the message as it is when the event is sent, and nothing is sent once the bot
  has left the conversation.

## Slash commands

A slash command belongs to a bot. When someone types `/hello world`, the server POSTs to the command's
URL, signed like events, with the command, the text after it (`world`), who ran it and in which
conversation. Nothing else is sent.

Answer within 3 seconds with `2xx` and, optionally, a JSON body:

```json
{"text": "Hello!", "response_type": "ephemeral"}
```

`ephemeral` shows the answer only to the person who ran the command; `in_channel` posts it in the
conversation. For longer work, answer at once and post the result later with the bot's token.
