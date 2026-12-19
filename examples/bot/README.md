# Example bot

A small bot that shows the three integration points of the server:

- **Outbound events**: the server POSTs signed events to `/events`. The bot checks the signature, ignores repeated deliveries and answers a mention in its thread.
- **REST API with a bot token**: the answer is posted with `POST /api/v1/threads/{root_message_id}/messages`. The event id is used as `client_msg_no`, so a retried event cannot post twice.
- **Slash commands**: the server POSTs a signed request to `/commands` when someone runs the command. The bot answers only to the caller (`ephemeral`), or in the conversation when the text starts with `public ` (`in_channel`).

It needs Node.js 22 or later and uses only the standard library: there is nothing to install.

## Set it up

In the admin console, under **Bots**:

1. Create a bot, for example "Helper".
2. Issue it a token with the `messages:write` scope. Copy the token (`bot_...`): it is shown once.
3. Open **Events** for the bot and create a subscription for the **Mention** event, with the address `http://<host where the bot runs>:8787/events`. Copy the signing secret (`whsec_...`).
4. Open **Slash commands** for the bot and create a command, for example `hello`, with the address `http://<host where the bot runs>:8787/commands`. Copy its signing secret.
5. Add the bot to a channel. Bots only see the conversations they are members of.

## Run it

```sh
API_URL=https://chat.example.com \
BOT_TOKEN=bot_... \
EVENT_SECRET=whsec_... \
COMMAND_SECRET=whsec_... \
HOST=0.0.0.0 PORT=8787 \
node bot.mjs
```

`HOST` defaults to `127.0.0.1`, which only works when the server runs on the same machine. The server must be able to reach the bot's address. It does not follow redirects.

Then, in the channel:

- Mention the bot: `@Helper deploy now`. It answers in the thread: "You said: @Helper deploy now".
- Type `/hello there`. Only you see the answer.
- Type `/hello public Shipped`. The bot posts "Shipped" in the channel.

## Without a public address: the WebSocket variant

`stream.mjs` does the same for mentions, but keeps a WebSocket open to the server instead of receiving events. Use it when the server cannot reach the bot, for example when the bot runs behind a firewall.

1. Issue the bot a token with `conversations:read`, `messages:read` and `messages:write`. No event subscription is needed.
2. Add the bot to a channel.
3. Run it:

```sh
API_URL=https://chat.example.com BOT_TOKEN=bot_... node stream.mjs
```

It sends a `ping` frame every `ping_interval_s` seconds (from the `hello` frame), and reconnects with backoff after a network failure. It stops when the server closes the connection with code 4401, which means the token was revoked or the bot was deactivated.

Events that happen while the bot is disconnected are not replayed over the WebSocket. If the bot must not miss any, use outbound events, which are retried, or catch up with the sync endpoints after reconnecting.

## Verify signatures in your own code

Every request carries `X-Signature-Timestamp` (Unix seconds) and `X-Signature: v1=<hex>`. To check them:

1. Compute HMAC-SHA256 with the secret over `v1:<timestamp>:<raw request body>`.
2. Compare it in constant time with the hex value after `v1=`.
3. Reject the request when the timestamp is more than 5 minutes away from your clock.

`verifySignature` in `bot.mjs` does all three. Use the raw body bytes, not re-serialized JSON.

Other rules for each kind of request:

- **Events**: answer 2xx within 10 seconds. Anything else is retried with backoff, 10 attempts in all, with the same `id`. Order is not guaranteed.
- **Slash commands**: answer within 3 seconds. They are not retried. For longer work, answer at once and post the result later with the API.

The full API is described in `docs/buyer/api-reference.md`.

## Tests

```sh
node --test bot.test.mjs
```

The server's integration tests also run both bots against a real server.
