# Installing without Docker (bare metal)

> **Status: not yet tested on a real server.** The scripts described here have been checked for syntax
> and with static analysis only; they have not yet been run end to end on Debian, Ubuntu or any other
> distribution. Try them on a test server first, and tell us what you find. The Docker installation
> ([deploying on your own server](../../deploy/README.md)) is the tested way to install.

The same software can run directly on a Linux server, as two systemd services, for organizations that
cannot or do not want to use Docker. Nothing else changes: the same single program serves the web app
and the API, the same PostgreSQL database holds the data, and Caddy handles HTTPS in the same four
modes.

| | Docker installation | Bare-metal installation |
|---|---|---|
| Programs | 3 containers: caddy, app, postgres | 2 systemd services: `<name>-app`, `<name>-caddy` |
| PostgreSQL | a container | your distribution's package, or a database you already run |
| Settings | `.env` in the folder you unpacked | `/etc/<name>/app.env` |
| Scripts | `deploy/scripts/` | `/opt/<name>/current/deploy/bare/` |
| Backups | same format: either installation can restore the other's backups | |

## Requirements

- Linux with **systemd**, amd64 or arm64, 2 vCPU / 4 GB RAM or more. Written for Debian 12 and Ubuntu
  24.04. RHEL-family systems (Rocky, Alma) are not tested and need the extra step in
  [PostgreSQL](#postgresql).
- Root access (`sudo`), and the tools `curl`, `openssl`, `tar`, `runuser`, `useradd` and `ss`
  (present on most servers; on Debian and Ubuntu: `apt install curl openssl tar util-linux passwd iproute2`).
- **PostgreSQL 16 or later**, which `install.sh` installs from your distribution if you do not bring
  your own. Older versions are untested: `install.sh` warns and asks before it continues. Debian 12's
  own package may be an older version; in that case use the PostgreSQL project's packages.
- A domain name and one of the HTTPS modes described in
  [Domain and HTTPS](configuration.md#domain-and-https).

The server needs no Go, Node or Docker: you build a release package on another machine.

## Build the release package

On a computer with this source code, Go, Node and pnpm (the same tools as for development):

```sh
pnpm install
deploy/bare/build-release.sh --arch amd64        # or --arch arm64
```

This writes `build/release/<name>-<version>-linux-amd64.tar.gz` and a `.sha256` file next to it. The
package contains:

- `app`: the server, with the web app and your brand built in;
- `caddy/`: the official Caddy binary of the version the Docker installation uses, with its licence.
  The script downloads it from Caddy's GitHub releases and checks it against the SHA-512 pinned in
  `deploy/versions.env`. Without internet access, download the archive elsewhere and set
  `CADDY_ARCHIVE=/path/to/caddy_<version>_linux_<arch>.tar.gz`;
- the scripts, the systemd unit templates, the Caddyfile template, `CHANGELOG.md`,
  `THIRD_PARTY_LICENSES.md` and this document as `README.md`.

**`<name>`** names the system users, directories and services. It is your brand name in lowercase
letters and digits (for example `acme`), unless you pass `--name`. You can also choose it when you
install. Do not change it afterwards. The examples below use the name `acme`.

## Install

Copy the package to the server, then:

```sh
tar -xzf acme-1.0.0-linux-amd64.tar.gz
sudo acme-1.0.0-linux-amd64/deploy/bare/install.sh
```

Like the Docker installation, the script asks how to get the HTTPS certificate, then for your domain,
a certificate email (automatic certificates only) and the first administrator's email. It then:

1. creates two system users that cannot log in: `acme` runs the app, `acme-caddy` runs Caddy;
2. copies the package to `/opt/acme/releases/<version>` and points `/opt/acme/current` at it;
3. writes `/etc/acme/app.env` with newly generated secrets;
4. installs PostgreSQL from your distribution's package sources if it is missing (it asks first),
   and creates a database and a role named `acme` with a random password, reachable on `127.0.0.1`
   only. To use a database you already run instead, pass
   `--database-url postgres://user:password@host:5432/dbname?sslmode=require`;
5. applies the database migrations and creates the first owner. **The one-time password is printed
   once**: copy it;
6. writes `/etc/acme/Caddyfile`, installs and starts the services `acme-app` and `acme-caddy`, and
   links the command `acme-app`.

Open `https://<your domain>`, sign in and change the password. Then:

1. **Save `/etc/acme/app.env` somewhere safe** (not only on this server). It contains
   `APP_ENCRYPTION_KEY`, which you need to restore a backup on another machine.
2. **Schedule backups** in root's crontab (`sudo crontab -e`):
   ```
   30 3 * * * /opt/acme/current/deploy/bare/backup.sh --quiet
   ```
   Copy `/var/backups/acme/` off the server yourself.

You can run `install.sh` again, for example after changing the HTTPS settings: existing secrets are
kept. It accepts the same values as the Docker script: `TLS_MODE=internal sudo -E .../install.sh
chat.example.com "" admin@example.com`.

## Where things are

| What | Where |
|---|---|
| Program files | `/opt/acme/releases/<version>/`; `/opt/acme/current` points at the version in use |
| Settings and secrets | `/etc/acme/app.env` (root only, mode 600) |
| HTTPS configuration | `/etc/acme/Caddyfile`, rewritten by `install.sh` and `upgrade.sh`; do not edit it |
| Your certificate (`TLS_MODE=files`) | `/etc/acme/certs/cert.pem` and `key.pem` |
| Uploaded files | `/var/lib/acme/files/` |
| Caddy's certificates and keys | `/var/lib/acme-caddy/caddy/` |
| Backups | `/var/backups/acme/<date>/` (set `BACKUP_DIR` to change) |
| Logs | the system journal: `journalctl -u acme-app`, `journalctl -u acme-caddy` |
| Services | `/etc/systemd/system/acme-app.service` and `acme-caddy.service` |

The services run with systemd's sandboxing: the app can write only to `/var/lib/acme` and listens on
`127.0.0.1` only; Caddy may bind ports 80 and 443 and nothing else. To change a service setting, use
a drop-in (`systemctl edit acme-app`) rather than editing the unit file, which upgrades rewrite.

## Settings

`/etc/acme/app.env` holds the same settings as `.env` in the Docker installation (see the
[configuration reference](configuration.md#environment-variables)), with these differences:

- Write values **without quotes** (`KEY=value`): systemd reads the file.
- `HTTP_ADDR` (default `127.0.0.1:8080`) is where the app listens. It must stay on `127.0.0.1`.
- `HTTP_PUBLISH` is used with `TLS_MODE=proxy` only: where Caddy listens for your gateway, default
  `127.0.0.1:8081`. In the other modes Caddy uses ports 80 and 443; other ports are not supported.
- With `TLS_MODE=proxy`, `TRUSTED_PROXIES` defaults to `127.0.0.1` (a gateway on this server). For a
  gateway on another machine, set its address, set `HTTP_PUBLISH` to an address that gateway can
  reach (for example `10.0.0.5:8081`), and run `install.sh` again.
- `POSTGRES_*`, `COMPOSE_*` and `HTTPS_PUBLISH` do not exist. `DATABASE_URL` is set by `install.sh`;
  `DB_LOCAL=true` marks a database `install.sh` created on this server.

After a change: `sudo systemctl restart acme-app`, or run `install.sh` again for anything about the
domain, HTTPS or the upload limit.

## PostgreSQL

**The database on this server.** `install.sh` connects with a password over `127.0.0.1`. Debian and
Ubuntu allow that by default. On RHEL-family systems the default `pg_hba.conf` may not: if
`install.sh` says it cannot connect, change the `host` lines for `127.0.0.1/32` and `::1/128` to
`scram-sha-256` in the cluster's `pg_hba.conf`, reload PostgreSQL and run `install.sh` again.

**A database you already run.** Create an empty database and a role that owns it, then pass the URL
with `--database-url`. The `citext` and `pg_trgm` extensions must be available. `backup.sh` needs
`pg_dump` of the server's major version or newer on this machine (`apt install postgresql-client-16`,
for example). Percent-encode special characters in the password inside the URL.

## Everyday commands

Run them as root. `acme-app` runs a command of the app with the service's user and settings.

| Command | What it does |
|---|---|
| `/opt/acme/current/deploy/bare/doctor.sh` | Checks the installation. Output is redacted and safe to send to support. |
| `/opt/acme/current/deploy/bare/backup.sh` | Database dump and uploaded files into `/var/backups/acme/<date>/`. Keeps `BACKUP_KEEP_DAYS` days. |
| `/opt/acme/current/deploy/bare/restore.sh <backup folder>` | Replaces the current data with a backup. Asks you to type your domain. |
| `/opt/acme/current/deploy/bare/upgrade.sh <package>` | Shows breaking changes, backs up, installs the new version, migrates, restarts. |
| `/opt/acme/current/deploy/bare/uninstall.sh` | Removes the services and program files. Data is kept unless you add `--purge-data`. |
| `/opt/acme/current/deploy/bare/demo.sh` | Adds fictional demo data for evaluation (see [demo data](../../deploy/README.md#demo-data)). |
| `acme-app version`, `acme-app admin create-owner --email …` | Commands of the app; run `acme-app` alone for the list. |
| `systemctl status acme-app acme-caddy` | Whether the services run. |

## Backups and moving between installations

`backup.sh` writes the same files as the Docker installation's `backup.sh`: `db.dump` (PostgreSQL
custom format), `files.tar.gz` (uploaded files, local storage only) and `MANIFEST`. What
[Backups, upgrades and troubleshooting](operations.md) says about what to keep safe and about
storage in the admin console applies unchanged.

`restore.sh` restores a backup from either installation. To move from Docker to bare metal (or back):

1. On the old server, run its `backup.sh`, and copy the backup folder and the old settings file.
2. On the new server, install **the same version**, then put the old `APP_ENCRYPTION_KEY` into the
   new settings file (replacing the generated one) and restart the app.
3. Run `restore.sh <backup folder>` on the new server.

With the database on this server, `restore.sh` drops and re-creates it. With your own database
(`--database-url`), it empties the `public` schema and restores into it.

## Upgrade

Build or obtain the package of the new version, copy it to the server, then:

```sh
sudo /opt/acme/current/deploy/bare/upgrade.sh acme-1.1.0-linux-amd64.tar.gz
```

The script shows the "Breaking changes" of the new version from its changelogs and asks you to
confirm, takes a backup, unpacks the package to `/opt/acme/releases/1.1.0`, applies the database
migrations while the old version keeps serving, switches `/opt/acme/current` and restarts. The three
most recent versions are kept.

If the new version does not become ready within about two minutes, the script switches back to the
previous program files and tells you. Migrations are written so that the previous version can usually
run on the migrated database, but this is not guaranteed: the script prints the `restore.sh` command
for the backup it took, which brings back the exact state before the upgrade.

## Troubleshooting

Start with `doctor.sh`; it checks the services, the app's health, the database (connection, version,
migrations, whether `pg_dump` can back it up), file permissions, disk space, the latest backup and the
certificate. Then look at the logs:

```sh
journalctl -u acme-app -n 200
journalctl -u acme-caddy -n 200
```

- **The app does not start** and the log mentions the database: check `DATABASE_URL`, and
  `pg_hba.conf` for a database on another machine.
- **Certificates are not issued** (`TLS_MODE=auto`): ports 80 and 443 must be reachable from the
  internet; check the firewall (`ufw`, `firewalld`) as well as your provider's.
- **Permission errors on files**: `chown -R acme: /var/lib/acme/files`.

## Uninstall

`uninstall.sh` stops and removes the services, the program files and the `acme-app` command. Settings,
data, the database, backups and the system users stay. `uninstall.sh --purge-data` also deletes the
uploaded files, Caddy's certificates, `/etc/acme`, the system users and, if `install.sh` created it,
the database and its role. You must type your domain to confirm. Backups and PostgreSQL itself stay.

## Not supported

- Distribution packages (`.deb`, `.rpm`), systems without systemd, Windows servers.
- More than one app process (as with Docker, a single instance only).
- SELinux policies on RHEL-family systems.
- Automatic upgrades: you run `upgrade.sh`.
