# Integrations

Five ways to connect other systems. All of them work with services on your own network; nothing goes
through us.

| You want to | Use | Set up in |
|---|---|---|
| Post messages into a channel from a script or another system (build results, alerts) | Incoming webhook | **Admin → Webhooks** |
| Read and write messages as a bot account | Bot token | **Admin → Bots** |
| Be told when something happens in the conversations a bot belongs to | Event subscription | **Admin → Bots → Events** |
| Let people run `/something` that calls your service | Slash command | **Admin → Bots → Slash commands** |
| Let employees use their own AI assistant (an MCP client) with their conversations | AI apps (MCP) | **Admin → AI apps** |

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

## AI apps (MCP)

Employees can connect an AI app of their own choice (a client of the Model Context Protocol, for
example an AI desktop assistant or a coding tool) to the workspace. The server follows the MCP
authorization specification (version 2026-07-28; older clients that use dynamic registration are also
accepted) and is tested with the official MCP Go SDK client. It has not yet been tested with specific AI
products; check that the app you plan to use supports remote MCP servers with OAuth sign-in. The app acts as that employee: it
sees only the conversations the employee can see, through the same access checks as the app and the
API. **It is off until an owner turns it on.**

What the owner decides, in **Admin → AI apps**:

| Setting | Choices |
|---|---|
| AI apps | Off (default) · Read only · Read and act (send messages, react, save, mark read) |
| Conversations apps can read | Everything the employee can read · Public channels only (never direct messages or private channels) |
| Which apps | Any app · Allowlist (only apps an owner allowed or added) |
| Personal tokens | Off (default) · On, for apps that cannot sign in through a browser |

Before turning it on, consider that an AI app sends what it reads to the AI service it uses. That service
is chosen by the employee, not by you, and is outside your organization. If that does not fit your data
policy, keep it off, restrict it to public channels, or use the allowlist. When it is switched on, every
member sees a notice once and the privacy page describes it; update your own privacy notice too (see
the [template](privacy-notice-template.md)).

How an employee connects an app:

1. **Settings → AI apps** shows the address to use, `https://<your domain>/mcp`.
2. They add it in their AI app as an MCP server (sometimes called a custom connector).
3. The app opens a page in the browser where they sign in and approve it. The page says what the app
   will be able to do under your settings.

No proxy change is needed: `/mcp`, `/oauth/...` and `/.well-known/oauth-...` are served by the app
container like every other path. The server must be reachable over HTTPS at its `PUBLIC_URL`, from
wherever the AI app runs.

How apps identify themselves. The server accepts three kinds of app:

- An app that publishes a client metadata document at an `https` address (the current MCP method). The
  server fetches it from the public internet (port 443 only, no redirects). If your server cannot reach
  the internet, add apps by hand instead.
- An app that registers itself (an older method, kept for compatibility). Only in "Any app" mode.
- An app an owner adds by hand in **Admin → AI apps → Add app**, with the redirect addresses from the
  app's documentation. Give the app the client ID shown afterwards.

An app's name is what the app says about itself; the consent page says so.

What you and the employee can see:

- The employee sees their connected apps and a log of what each app did, with the conversations it read,
  for the last 90 days. They can disconnect an app at any time.
- Owners and administrators see which apps are used, by whom, which tool and how many items came back.
  They do **not** see the conversations, search words or any content.
- Messages an AI app sends show "Sent via <app name>".

Limits: 60 calls a minute for each token, and at most 5,000 items read for each person a day, so the
service is not a bulk export. Access tokens last 1 hour and are renewed by the app; changing the password,
signing out other devices, resetting two-factor authentication or deactivating the account disconnects
every app. Blocking an app in **Admin → AI apps** disconnects it for everyone. Guests and bots cannot use
AI apps.

The tools an app gets: search messages, list conversations, read a conversation or a thread, find people,
list saved messages; with "Read and act" also send a message (to a conversation, a thread or a person),
add a reaction, save a message and mark a conversation read. Apps cannot edit or delete messages, read
file contents, or use any administrator function.

