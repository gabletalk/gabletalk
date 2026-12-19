# Configuration reference

Everything the server needs at startup comes from environment variables in `.env` at the root of the
release folder. `deploy/scripts/install.sh` creates `.env` from `.env.example` and fills in the secrets.
Email, file storage and other third-party services are normally set up later in the admin console, not
here (see [Email and file storage](../../deploy/README.md#email-and-file-storage)).

After editing `.env`, apply it with:

```sh
docker compose --env-file deploy/versions.env --env-file .env -f deploy/docker-compose.yml up -d
```

Keep `.env` readable only by its owner (`chmod 600 .env`; `install.sh` does this) and keep a copy
somewhere other than the server. Never commit it to a repository.

## Domain and HTTPS

The bundled Caddy container serves the app over HTTPS for the domain in `APP_DOMAIN`. How it gets a
certificate is set by `TLS_MODE` in `.env`. `install.sh` asks on the first install and keeps the answer;
to change it later, set `TLS_MODE` (and the values the new mode needs) in `.env` and re-run
`deploy/scripts/install.sh`. You can also choose it up front, for example
`TLS_MODE=internal deploy/scripts/install.sh`.

| `TLS_MODE` | Use it when | You provide |
|---|---|---|
| `auto` (default) | The server is reachable from the internet. | A public DNS name; ports 80 and 443 open to the internet; `ACME_EMAIL`. |
| `files` | You have a certificate already: from a public CA, or from your company's own CA. | `deploy/certs/cert.pem` and `deploy/certs/key.pem`. |
| `internal` | Internal network, no company CA. | Installing one root certificate on every device. |
| `proxy` | Your own gateway or load balancer (nginx, F5, a cloud load balancer) already handles HTTPS. | The gateway configuration. |

With `files`, `internal` and `proxy` the server does not need to be reachable from the internet, and
`APP_DOMAIN` can be a name that only your internal DNS knows, such as `chat.corp.example.com`. It must
be a name, not an IP address. Installing and upgrading still download container images and build
dependencies, so the server needs outgoing internet access at those times. An installation with no
internet access at all is not supported in this version.

### `auto`: public certificate

Caddy obtains and renews a certificate from Let's Encrypt.

- The domain's DNS `A` (or `AAAA`) record must point at the server.
- Ports 80 and 443 must be reachable from the internet.
- `ACME_EMAIL` must be a real address; the certificate authority sends expiry notices to it.

`install.sh` warns when the domain has no DNS record yet. HTTPS starts working as soon as the record
resolves; you do not need to re-run anything.

### `files`: your own certificate

Put the certificate in `deploy/certs/cert.pem` and its private key in `deploy/certs/key.pem`, both
in PEM format. `cert.pem` must start with the server certificate, followed by any intermediate
certificates. `install.sh` and `doctor.sh` check three things: the key belongs to the certificate, the
certificate is valid for `APP_DOMAIN`, and it has not expired.

Caddy does not renew a certificate you provide. Before it expires, replace both files and re-run
`deploy/scripts/install.sh`, or restart Caddy:

```sh
docker compose --env-file deploy/versions.env --env-file .env -f deploy/docker-compose.yml restart caddy
```

`doctor.sh` warns when fewer than 30 days are left.

### `internal`: Caddy's own certificate authority

Caddy creates its own certificate authority (CA) and issues and renews the server certificate itself.
At the end, `install.sh` exports the CA's root certificate to `deploy/certs/internal-root.crt` and
prints its fingerprint. Devices trust the app only after that root certificate is installed as a
trusted root, for example by group policy (Windows), a configuration profile or MDM (macOS, iOS), or
your device management for Android. Check the fingerprint when you install it. Keep the `caddy_data`
volume: it holds the CA's private key. If you lose it, Caddy creates a new CA, and every device has to
trust the new root.

Tested: `curl` refuses the connection without the root certificate and accepts it with the root.
**Not tested:** browsers, the desktop app and the mobile apps with an internal CA. Browsers and the
desktop app use the operating system's trusted roots, so they should work once the root is installed
there. Android apps do not trust root certificates that a person installs
themselves. Unless your device management installs the root as a system certificate, use `files`
with a certificate your phones already trust.

### `proxy`: behind your own gateway

Your gateway terminates HTTPS and forwards plain HTTP to Caddy, and Caddy forwards to the app.

- `HTTP_PUBLISH` is the address the gateway connects to. `install.sh` sets `127.0.0.1:8081`, for a
  gateway on the same server. For a gateway on another machine, set it to a port such as `8081`, and
  allow only the gateway to reach that port in your firewall.
- `TRUSTED_PROXIES` lists the gateway's own addresses: IP addresses or CIDR ranges, separated by
  spaces. Only these may tell the app the client's address in `X-Forwarded-For`. Left empty,
  `install.sh` sets the address that a gateway on the same server connects from (the gateway address
  of the Docker network, for example `172.18.0.1`). For a gateway elsewhere, set its address. Do not use
  `private_ranges` or a range that covers your users: Caddy reads the header from the right and
  skips trusted addresses, so it would skip your users too, and many people would share one address
  in sign-in rate limits and the audit log. This also means a gateway may either replace the header or
  append to it; a client cannot pass off a value it sends itself.
- `HTTPS_PUBLISH` is set to `127.0.0.1:8443`, so that the gateway can use port 443. In this mode Caddy
  does not use it.
- The gateway must pass the `Host` header and WebSocket upgrades through, must not buffer, must allow
  uploads of `UPLOAD_MAX_MB`, and must keep idle connections open for at least a minute.
  `deploy/nginx-gateway.conf.example` is a tested nginx configuration (nginx 1.30: sign-in,
  WebSocket, a 20 MB upload, and the client address as recorded).

`APP_PUBLIC_URL` stays `https://` + `APP_DOMAIN`: the address people use, which is the gateway's.

### Changing the domain

Set `APP_DOMAIN` and `APP_PUBLIC_URL` in `.env`, update DNS (and the certificate files, with `files`),
then re-run `deploy/scripts/install.sh`. It keeps existing secrets and re-renders the Caddy
configuration. Desktop and mobile apps that were set up with the old address must be pointed at the
new one.

## Environment variables

**Required** values have no default; the app refuses to start without them and names the missing ones.

### Site

| Variable | Default | Meaning |
|---|---|---|
| `APP_DOMAIN` | — (**required** by the scripts) | Domain name, for example `chat.example.com`. See [Domain and HTTPS](#domain-and-https). |
| `TLS_MODE` | `auto` | How HTTPS certificates are obtained: `auto`, `files`, `internal` or `proxy`. |
| `ACME_EMAIL` | empty | Email for certificate notices. **Required** with `TLS_MODE=auto`. |
| `TRUSTED_PROXIES` | empty | `proxy` only: your gateway's addresses. **Required** with `TLS_MODE=proxy`; left empty, `install.sh` sets the address of a gateway on the same server. |
| `HTTP_PUBLISH` | `80` | Host port Caddy answers HTTP on: a port, or `address:port`. |
| `HTTPS_PUBLISH` | `443` | Host port Caddy answers HTTPS on: a port, or `address:port`. |
| `APP_PUBLIC_URL` | — (**required**) | `https://` + the domain. Used in links in emails and to check the `Origin` of browser requests. `install.sh` derives it from `APP_DOMAIN`. |
| `WORKSPACE_NAME` | `Workspace` | Workspace name given when the first owner is created. Owners rename it later in **Admin → Workspace settings**. |
| `COOKIE_SECURE` | `true` | Leave `true`. `false` is only for plain-HTTP local development. |
| `DEV_ALLOWED_ORIGINS` | empty | Development only: extra origins (comma-separated) allowed to call the API. |
| `HTTP_ADDR` | `:8080` | Listen address inside the container. The bundled compose file sets it; leave it alone. |

### Docker Compose

| Variable | Default | Meaning |
|---|---|---|
| `COMPOSE_PROJECT_NAME` | `workspace` | Prefix of container and volume names. Do not change after installation: the data volumes would no longer be found. |
| `COMPOSE_PROFILES` | empty | `s3` also starts the bundled SeaweedFS object store (experimental). |

### Database

| Variable | Default | Meaning |
|---|---|---|
| `POSTGRES_USER`, `POSTGRES_DB` | `app` | Database user and name of the bundled PostgreSQL. |
| `POSTGRES_PASSWORD` | generated | Random value written by `install.sh`. |
| `DATABASE_URL` | built by `install.sh` (**required**) | Connection string. Set it yourself only to use an external PostgreSQL 16 or later. |
| `DB_MAX_CONNS` | chosen from the CPU count | Maximum connections the app opens. |

### Secrets

Both are generated by `install.sh`. Do not edit them by hand.

| Variable | Meaning |
|---|---|
| `APP_ENCRYPTION_KEY` (**required**) | 32 random bytes, base64. Encrypts the third-party credentials stored in the database (email password, storage keys and similar). **Back it up with your backups.** If it is lost, those credentials cannot be decrypted and must be entered again; messages and files are not affected (they are not encrypted by the app). |
| `SESSION_SECRET` (**required**, at least 32 characters) | Signs CSRF tokens and links. Changing it signs every user out. |

### Email (SMTP)

Leave these empty and set up email in **Admin → Third-party services → Email** instead. If `SMTP_HOST` is
set here, these values win and the console shows email read-only.

| Variable | Default | Meaning |
|---|---|---|
| `SMTP_HOST` | empty | Mail server. Empty = use the admin console settings, or no email. |
| `SMTP_PORT` | `587` | |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | empty | |
| `SMTP_TLS` | `starttls` | `starttls`, `tls`, or `none` (development only). |
| `SMTP_FROM` | empty | Sender address, for example `no-reply@example.com`. Emails show it with `email_from_name` from `branding/brand.yaml` as the sender name; to use another name, write it here: `Acme IT <no-reply@example.com>`. |

**Without email** the system keeps working: invitations are shared as links, and administrators
create password-reset links by hand for people who forgot their password.

### File storage

Keep `STORAGE_DRIVER=local` and add S3-compatible storage in **Admin → Third-party services → File
storage** if you want it. `STORAGE_DRIVER=s3` here makes the `S3_*` values win and the console
read-only.

| Variable | Default | Meaning |
|---|---|---|
| `STORAGE_DRIVER` | `local` | `local` or `s3`. |
| `STORAGE_LOCAL_PATH` | `/data/files` | Path inside the container, backed by the `files` Docker volume. |
| `S3_ENDPOINT` | empty | Empty for AWS S3; required for other S3-compatible services. |
| `S3_REGION`, `S3_BUCKET`, `S3_ACCESS_KEY`, `S3_SECRET_KEY` | empty | |
| `S3_FORCE_PATH_STYLE` | `false` | Usually `true` for SeaweedFS and other self-hosted stores. |
| `S3_DOWNLOAD_MODE` | `redirect` | `redirect`: browsers download from a bucket link valid for 5 minutes. `proxy`: files go through the server (use it when browsers cannot reach the bucket). |
| `UPLOAD_MAX_MB` | `100` | Per-file upload limit. Caddy enforces the same value, so after changing it re-run `install.sh` to re-render the Caddy configuration, then restart. Administrators can lower the limit in the console but not raise it above this value. |

### Security, logging, backups

| Variable | Default | Meaning |
|---|---|---|
| `LOGIN_FAIL_LIMIT` | `10` | Failed sign-ins for one account within 15 minutes before further attempts are refused until the 15 minutes are up. Independently, one IP address may fail 40 times in 15 minutes. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. Logs never contain message text or request bodies; email addresses, tokens and IP addresses are masked. |
| `TZ` | `UTC` | Time zone of the containers (log timestamps). |
| `BACKUP_KEEP_DAYS` | `7` | `backup.sh` deletes its backups older than this. |
| `BOOTSTRAP_OWNER_EMAIL` | empty | Used by `install.sh` only: email of the first owner. |

## Command-line tools

The `app` binary inside the container has a few commands for operators. Run them from the release
folder:

```sh
docker compose --env-file deploy/versions.env --env-file .env -f deploy/docker-compose.yml \
  run --rm --no-deps app <command>
```

| Command | What it does |
|---|---|
| `version` | Prints the version. |
| `migrate` | Applies database migrations and exits. `serve` (the default) also applies them at start. |
| `admin create-owner --email <address>` | Creates the first owner and prints a one-time password, which must be changed at the first sign-in. `install.sh` runs it for you. |
| `user purge-messages <user>` | Deletes every message the user sent: the text, attachments, reactions, mentions and pins go, each message shows as deleted for everyone, and copies forwarded elsewhere lose the text too. Meant for legal requests such as a former employee's erasure request. `<user>` is the email address shown in **Admin → Members** (or the user's id). Prints how many messages were deleted and writes an audit log entry. |
| `demo seed` | Adds fictional demo members and conversations. For evaluation installations only (see [Demo data](../../deploy/README.md#demo-data)). |

`purge-messages` cannot be undone from the app, but the messages remain in older backups until they
expire (`BACKUP_KEEP_DAYS`).
