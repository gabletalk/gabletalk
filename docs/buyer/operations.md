# Backups, upgrades and troubleshooting

All commands run from the release folder on the server (the folder that holds `.env` and `deploy/`).
The scripts talk only to your Docker daemon and to the registries that host the pinned images; none
of them sends anything to us.

## What to keep safe

| Item | Where | Why |
|---|---|---|
| `.env` | release folder | Holds `APP_ENCRYPTION_KEY` and the database password. **Not part of backups.** Keep a copy somewhere other than the server and other than where your backups go. |
| Backups | `backups/<UTC time>/` | Database and uploaded files. Copy them off the server yourself. |
| Object storage | your S3-compatible provider | Files stored there are not in `backups/`; use the provider's versioning or replication. |

Keeping `.env` and the database backups apart matters: the third-party credentials stored in the
database (email password, storage keys) can be decrypted only with both.

## Backups

```sh
deploy/scripts/backup.sh            # prints progress
deploy/scripts/backup.sh --quiet    # for cron
```

Each run writes a new folder `backups/<UTC time>/` (readable only by its owner):

| File | Contents |
|---|---|
| `db.dump` | Full PostgreSQL dump (`pg_dump` custom format). |
| `files.tar.gz` | Uploaded files from the server's disk. Only with `STORAGE_DRIVER=local`. |
| `MANIFEST` | Time and storage driver. |

Backups older than `BACKUP_KEEP_DAYS` (default 7) are deleted by the next run. If files are kept in
S3-compatible storage, the script says so and does not copy them.

Schedule it, for example every night at 03:00 with `crontab -e`:

```
0 3 * * * /path/to/release/deploy/scripts/backup.sh --quiet
```

Messages deleted in the app, removed by message retention or by `app user purge-messages` stay in the
backups made before that until those backups expire.

## Restore

```sh
deploy/scripts/restore.sh backups/20261216T030000Z
```

Restoring **replaces** the current database (and, with local storage, all uploaded files). The script:

1. checks the backup folder and reminds you that `.env` must hold the same `APP_ENCRYPTION_KEY` as when
   the backup was made;
2. asks you to type your domain name to confirm;
3. takes a safety backup of the current state;
4. stops the app and Caddy, restores the database and files, applies migrations and starts everything.

Everyone stays signed in only if their session existed at the time of the backup; others sign in
again.

### Moving to a new server (disaster recovery)

1. Install Docker on the new server and unpack **the same release** you were running.
2. Put your saved `.env` in the release folder.
3. Copy the backup folder over and run `deploy/scripts/restore.sh <backup folder>`.
4. Point the domain's DNS record at the new server. Caddy obtains a new certificate by itself.

## Upgrade

1. Read the release notes (`CHANGELOG.md` in the release), especially **Breaking changes**.
2. Unpack the new release over the current folder. Keep your `.env` and `backups/`.
3. Run the upgrade with the new version number:

   ```sh
   deploy/scripts/upgrade.sh 1.1.0
   ```

The script shows the breaking changes for that version and asks you to confirm, takes a backup, pulls
the new images (or builds the app image when you build from source), applies database migrations and
restarts. Users see a short interruption; their apps reconnect by themselves. At the end it prints the
command that would roll back.

### Roll back

Database migrations only move forward, so rolling back means going back to the backup taken by the
upgrade:

1. Unpack the **previous** release over the folder again (keep `.env` and `backups/`).
2. Run the restore command that `upgrade.sh` printed, for example
   `deploy/scripts/restore.sh backups/20261216T101500Z`.

Anything posted between the upgrade and the rollback is lost. Roll back soon after an upgrade, or not
at all.

## Troubleshooting

```sh
deploy/scripts/doctor.sh
```

`doctor.sh` only reads. It checks:

- the environment: Docker and the compose plugin, `.env` present with mode 600, required values set;
- that the containers are running;
- that the app answers `/healthz` and `/readyz`;
- PostgreSQL: accepts connections, no half-applied migration;
- storage: the file volume exists and the app can write to it;
- disk: at least 5 GB free;
- the network and the HTTPS certificate.

It exits with 0 when nothing failed (warnings allowed) and 1 otherwise. Its output masks email
addresses, IP addresses, tokens and secrets, so you can send it to whoever supports you.

Logs:

```sh
docker compose --env-file deploy/versions.env --env-file .env -f deploy/docker-compose.yml logs --tail 200 app
```

Logs never contain message text or request bodies.

Common problems:

| Symptom | Likely cause |
|---|---|
| Browser shows a certificate error right after installing | `TLS_MODE=auto`: DNS does not point at the server yet, or ports 80/443 are blocked; fix it and Caddy retries by itself. `internal`: the device does not trust `deploy/certs/internal-root.crt` yet. `files`: run `doctor.sh`, which checks the certificate files. |
| Uploads of large files fail | `UPLOAD_MAX_MB` too low, or changed without re-running `install.sh` (see [Configuration](configuration.md#file-storage)). |
| Email settings page says the saved settings cannot be decrypted | `APP_ENCRYPTION_KEY` in `.env` is not the one used when they were saved. Restore the right `.env`, or enter the settings again. |
| Everyone was signed out | `SESSION_SECRET` changed. |

## Uninstall

```sh
deploy/scripts/uninstall.sh               # removes the containers; keeps data, .env and backups
deploy/scripts/uninstall.sh --purge-data  # also deletes the database, files and certificates
```

`--purge-data` cannot be undone and asks you to type your domain name first.
