# Deploying on your own server

You need a Linux server (2 vCPU / 4 GB RAM or more, amd64 or arm64) with Docker and the Docker Compose plugin installed, and a domain name whose DNS record points at the server. For HTTPS you choose one of four modes: a certificate obtained automatically from a public certificate authority (ports 80 and 443 open to the internet), your own certificate, a certificate authority built into the server, or your own gateway in front (see [Domain and HTTPS](../docs/buyer/configuration.md#domain-and-https)). The last three work on an internal network.

Cannot use Docker? See [installing without Docker](../docs/buyer/bare-metal.md) (not yet tested on a real server).

More documentation: [configuration reference](../docs/buyer/configuration.md), [backups, upgrades and troubleshooting](../docs/buyer/operations.md), and the [index of all documents](../docs/buyer/README.md).

## Install

```sh
deploy/scripts/install.sh
```

The script asks how to get the HTTPS certificate, then for your domain, a certificate email (automatic certificates only) and the first administrator's email. It then generates all secrets into `.env`, builds the app image, starts everything and prints a one-time password for the administrator. Open `https://<your domain>` and sign in. Change the password right away.

Then do two things:

1. **Save `.env` somewhere safe** (not only on this server). It contains `APP_ENCRYPTION_KEY`, which you need to restore a backup on another machine.
2. **Schedule backups**, for example with `crontab -e`:
   ```
   0 3 * * * /path/to/deploy/scripts/backup.sh --quiet
   ```
   Copy the `backups/` folder off the server yourself; backups on the same disk do not protect you from losing the server.

## Everyday commands

| Command | What it does |
|---|---|
| `deploy/scripts/doctor.sh` | Checks the installation. Output is redacted and safe to send to support. |
| `deploy/scripts/backup.sh` | Database dump and uploaded files into `backups/<date>/`. Keeps `BACKUP_KEEP_DAYS` days. |
| `deploy/scripts/restore.sh backups/<date>` | Replaces the current data with a backup. Asks you to type your domain. |
| `deploy/scripts/upgrade.sh <version>` | Unpack the new release over this folder first. Shows breaking changes, backs up, migrates, restarts. Rolling back: see [operations](../docs/buyer/operations.md#roll-back). |
| `deploy/scripts/uninstall.sh` | Removes the containers. Data is kept unless you add `--purge-data`. |
| `deploy/scripts/demo.sh` | Adds fictional demo members, channels and messages for trying the product out. See below. |

### Demo data

On an installation you use for evaluation, `deploy/scripts/demo.sh` adds eight fictional members, public and private channels (one with a Chinese name), direct messages, threads, reactions, a pinned message, an image and a CSV file, spread over the past six days. Sign in as the owner to look around.

- The demo members use the reserved domain `demo.invalid` and have no password, so nobody can sign in as them.
- Running the script again adds nothing.
- There is no command to remove demo data. Do not run it on the workspace your company works in.

## Email and file storage

Both are set up by an **owner** in the admin console: **Admin → Third-party services**. Changes take effect without a restart. Administrators who are not owners do not see this page.

- Every change is tested before it is saved: email settings send a test message to you; storage settings write, read and delete a small test file. If the test fails, nothing is saved and the page shows the provider's error.
- Passwords and secret keys are stored encrypted with `APP_ENCRYPTION_KEY` and are never shown again (only the last 4 characters of long values). Changes are recorded in the audit log without any values.
- Keep `.env` and your database backups in **different places**. A leaked database backup alone does not reveal these credentials; both together do.
- If `APP_ENCRYPTION_KEY` is lost or changed, the page says the saved settings cannot be decrypted. Enter them again.

**Email (SMTP).** Without email the system still works: invitations are links only, and administrators create password-reset links by hand.

**File storage.** Files are stored on this server's disk by default. To use AWS S3 or a service with an S3-compatible API (for example Cloudflare R2 or Tencent Cloud COS), choose **Add S3-compatible storage**, then **Send new uploads here**.

- **Endpoint**: leave empty for AWS S3. Otherwise use the region endpoint **without** the bucket name, for example `https://cos.ap-chengdu.myqcloud.com` for Tencent Cloud COS. (If you paste the bucket's own domain, the bucket part is removed for you.)
- **Downloads**: "Direct from the bucket" sends browsers a link to the bucket that expires after 5 minutes (access is checked first). Choose "Through this server" if people's browsers cannot reach the bucket.
- Switching storage only affects new uploads. Existing files are still read from where they were saved, so keep the old storage available: do not delete the old bucket or let the account lapse, or those files can no longer be opened. Moving old files to the new storage is not supported yet.
- If the storage that receives uploads is unreachable, uploads fail with an error. They never fall back to this server's disk.
- **Backups**: `backup.sh` saves files on this server's disk only. Back up a bucket with your provider's tools (for example versioning or replication); `backup.sh` reminds you when such storage is configured.

Tested with Tencent Cloud COS and SeaweedFS. Other S3-compatible services are expected to work but have not been tested by us.

**Environment variables instead.** If `SMTP_HOST` is set in `.env`, or `STORAGE_DRIVER=s3` with the `S3_*` values, those win and the console shows that service read-only (see `.env.example`). After editing `.env`, run `docker compose --env-file deploy/versions.env --env-file .env -f deploy/docker-compose.yml up -d`. A bundled SeaweedFS store is available with `COMPOSE_PROFILES=s3` (experimental; you create the bucket yourself, and downloads must go through the server).

## Message retention

By default messages are kept forever. An **owner** can change this in **Admin → Message retention**: one policy for the whole workspace, and a different one for individual channels. Direct messages and group DMs always follow the workspace policy.

- Expired messages, their reactions, pins and attachments are **deleted permanently** by a cleanup that runs every hour. They cannot be recovered from the app.
- A change that keeps messages for a shorter time shows how many messages and files it will delete and must be confirmed. It takes effect **24 hours later**; until then you can undo it. Keeping messages longer takes effect at once.
- Members see the retention period in each channel's details and on the privacy page. Every change, and every cleanup (counts only, never message text), is recorded in the audit log.
- **Backups are not affected.** Deleted messages remain in the database dumps and file copies made by `backup.sh` (and in any bucket versioning) until those expire. If you need deleted messages to be gone everywhere, set `BACKUP_KEEP_DAYS` and your bucket's retention accordingly.

## Notes

- Run exactly one `app` instance. Version 1.0 does not support more.
- The database and the app are never exposed to the internet; only Caddy listens (on 80 and 443, or on `HTTP_PUBLISH` behind your gateway).
- Nothing in these scripts contacts us or any third party. The scripts only talk to your Docker daemon and the container registries that host the pinned images.
- Image versions are pinned in `deploy/versions.env`.
- Disaster recovery: on a new server, install the same version, put your saved `.env` in place, then run `restore.sh`.
