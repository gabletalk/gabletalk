# Gabletalk — community edition

English | [简体中文](README.zh-CN.md)

**Team chat you host on your own servers.** Channels, threads, direct messages, files and search
in one calm workspace in the browser, running on your own infrastructure with PostgreSQL, under
your own name and logo.

![The web app showing the #engineering channel with messages, mentions and formatted text](docs/buyer/images/channel.webp)

## What you get

- **Conversations**: public and private channels, direct messages and group messages, threads
  that keep side discussions tidy, @mentions and emoji reactions.
- **Finding things again**: full-text search across messages and files with filters, in English
  and Chinese; saved messages, pinned messages and reminders.
- **Files**: share files and images in any conversation; stored on local disk or any
  S3-compatible storage.
- **Admin console**: members and invitations, guests, channels, workspace settings, message
  retention, custom emoji, webhooks, bots and an audit log.
- **AI apps (MCP)**: employees can connect AI assistants and coding tools that support the Model
  Context Protocol, which then search, read and send messages for them. Off until the owner turns it
  on; an app sees only what its employee can see, and the owner can limit apps to reading, or to
  public channels.
- **Security and privacy**: two-factor sign-in; admins cannot read direct messages or private
  channels they are not in.
- **Your brand**: product name, logo and colours from one file; light and dark themes; English
  and Simplified Chinese.
- **Light to run**: three containers (a reverse proxy, the app and PostgreSQL) with scripted
  install, backup and upgrade.

| Threads | Search | Dark theme |
|---|---|---|
| ![A thread open beside the channel](docs/buyer/images/thread.webp) | ![Search results for "release" next to a group conversation](docs/buyer/images/search.webp) | ![The #design channel in the dark theme](docs/buyer/images/dark.webp) |

Product site: [gabletalk.com](https://gabletalk.com)

## Licence

This is the **community edition**: the server and the web client. It is **source-available, not
open source**: you may read, modify and run it **inside your own organization** free of charge,
but you may not sell it, host it for others or deploy it for another organization. See
[`LICENSE.md`](LICENSE.md) for the exact terms.

There is no hosted service, no licence server and no remote switch: the software runs entirely
on your infrastructure.

## Editions

| | Community (this repository) | Commercial |
|---|---|---|
| Server and web client, including the admin console | ✓ | ✓ |
| Desktop app (Windows, macOS): source and build scripts | — | ✓ |
| Android and iOS app: source and build scripts | — | ✓ |
| Commercial modules (for example message translation, voice and video calls), sold one by one | — | ✓ |
| Updates and technical support | community only | one year, renewable |

Deployment and app build-and-publish services are available separately with the commercial edition.

## Commercial modules

Each module is sold on its own; buy only the ones you need. A buyer gets the source of the modules
they bought, merged with this edition and ready to build. Modules run on your servers like the rest
of the product, with no licence check and no connection to us.

- **Desktop app** (Windows, macOS): notifications, badges and deep links; runs in the tray; app
  updates are served from your own server, with a download page for your staff. Built and signed
  under your own name.
- **Mobile app** (iPhone, Android): channels, threads and direct messages on the phone, with push
  notifications. Published under your own Apple and Google developer accounts; your server talks to
  Apple and Google directly, with no relay service in between.
- **Voice and video calls**: calls in direct and group messages, and drop-in calls in channels;
  mute, camera, screen sharing and adding people; a short call record in the conversation. Media
  goes through a media server you run yourself (LiveKit, Apache-2.0); calls are not recorded.
- **Message translation**: a Translate action on messages, into each person's own language. Off
  until an admin turns it on; connects to a service with an OpenAI-compatible chat API, including a
  model server on your own network, and tells each person where the text goes before their first
  translation.

![The desktop app on macOS showing the #general channel](docs/buyer/images/desktop.webp)

<img src="docs/buyer/images/m-list.webp" width="240" alt="The iPhone app showing the channel list"> <img src="docs/buyer/images/m-channel.webp" width="240" alt="The iPhone app showing the #engineering channel">

To buy modules or the deployment and app publishing services, contact us through
[gabletalk.com](https://gabletalk.com).

## Deploy on a server

One Linux host with Docker runs three containers: Caddy (HTTPS), the app and PostgreSQL.

```sh
deploy/scripts/install.sh chat.example.com admin@example.com owner@example.com
```

Full instructions, backups and upgrades: [`deploy/README.md`](deploy/README.md).
Email (SMTP) and S3-compatible file storage are set up afterwards by an owner in the admin console
(**Admin → Third-party services**); see [`deploy/README.md`](deploy/README.md#email-and-file-storage).

## Your brand

The product name, logo, colours and domain come from one file, `branding/brand.yaml`. Run
`pnpm brand` after changing it.

All buyer documentation: [`docs/buyer/README.md`](docs/buyer/README.md).

## Develop locally

Requirements: Docker, Go 1.26+, Node 22.12+ (`.nvmrc`) and pnpm (`corepack enable`).

```sh
pnpm install
make dev        # PostgreSQL + API server + web client at http://localhost:5173
```

The first `make dev` creates `owner@example.com` and prints a one-time password; sign in and
change it. If port 5173 or 18080 is taken: `WEB_PORT=5180 API_PORT=18081 make dev`.

| Command | What it does |
|---|---|
| `make test` | Go tests and web unit tests (Go integration tests need `TEST_DATABASE_URL`) |
| `make ci` | Every check: lint, tests with a throwaway database, build, licence policy |
| `make e2e` | Browser end-to-end tests against a real server and database (needs Docker) |
| `make licenses` | Checks every shipped dependency against the licence policy |
| `make docker-build` | Builds the production image |

## Repository layout

| Path | Contents |
|---|---|
| `server/` | Go service: HTTP API, WebSocket, background jobs, migrations |
| `apps/web/` | React web client, including the `/admin` console |
| `packages/protocol/` | OpenAPI and WebSocket event definitions, contract scenarios |
| `packages/client-sdk/` | TypeScript SDK (REST + real-time sync) |
| `packages/i18n/` | Shared translations (English, Simplified Chinese) |
| `branding/`, `scripts/brand/` | Brand file and the generator for themes and assets |
| `deploy/` | Docker Compose, Caddy, install/backup/upgrade scripts |
| `e2e/` | Playwright end-to-end tests |

## Licences

This edition: [`LICENSE.md`](LICENSE.md). Third-party components and their licences:
[`THIRD_PARTY_LICENSES.md`](THIRD_PARTY_LICENSES.md).
