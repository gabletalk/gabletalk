# Changelog

Changes that matter to the people who install and run this software. `deploy/scripts/upgrade.sh <version>`
reads the section of that version and shows its **Breaking changes** before it does anything.

Format: one `## <version>` section per release, newest first, with any of these subsections:
`### Breaking changes` (anything you must do or check before or after upgrading), `### Added`,
`### Changed`, `### Fixed`, `### Security`. Versions follow `MAJOR.MINOR.PATCH`.

## Unreleased

### Breaking changes

- `branding/brand.yaml`: the unused `domain` key is no longer accepted; remove it. The server's domain is
  `APP_DOMAIN` in `.env`.

### Added

- AI apps (MCP): employees can connect AI apps that support the Model Context Protocol, such as desktop
  AI assistants and coding tools, at `https://<your domain>/mcp`. An app acts as the employee who
  signed in and approved it, and sees only what that employee can see. Off until the owner turns it on
  (**Admin → AI apps**), where the owner also chooses read-only or read and write, all conversations or
  public channels only, any app or an allowlist, and whether employees may create personal tokens.
  Messages an app sent are labelled with its name. A new database migration adds the tables; no
  `.env` or proxy changes are needed. See docs/buyer/integrations.md, "AI apps (MCP)".
- HTTPS on internal networks: `TLS_MODE` in `.env` chooses between a public certificate (`auto`, as
  before), your own certificate (`files`), a certificate authority built into the server (`internal`)
  and your own gateway in front (`proxy`, with a tested nginx sample). `install.sh` asks on the first
  install; existing installations stay on `auto`. New `.env` values: `TLS_MODE`, `TRUSTED_PROXIES`,
  `HTTP_PUBLISH`, `HTTPS_PUBLISH`. See docs/buyer/configuration.md, "Domain and HTTPS".
- `email_from_name` in `branding/brand.yaml` is now the display name of the sender of emails, unless
  `SMTP_FROM` already contains a name.
- Owners can link the organization's own privacy notice (**Admin → Workspace settings → Privacy notice
  link**). Everyone sees the link on the privacy page of the web, desktop and mobile apps.
- `app user purge-messages` also takes an email address.
- `deploy/scripts/doctor.sh` also runs the checks of optional parts (`deploy/scripts/doctor-*.sh`), and
  `deploy/scripts/upgrade.sh` also shows the breaking changes listed in their changelogs
  (`CHANGELOG-*.md`).
- Installing without Docker (not yet tested on a real server): `deploy/bare/build-release.sh` builds a
  release package with the app and the Caddy binary, and the scripts in `deploy/bare/` install it on a
  Linux server with systemd as two services, with PostgreSQL from the distribution or your own database.
  Backups have the same format as the Docker installation's, so either can restore the other's. See
  docs/buyer/bare-metal.md.

### Changed

- Search takes a single Chinese, Japanese or Korean character as a search term; other terms still need
  at least 2 characters. This applies to message and file search in all apps and to AI apps.

### Fixed

- AI apps (MCP): messages with attachments now report each file's size (it was always empty).
- The deployment scripts no longer misread a port as free, or PostgreSQL as stopped, when `grep -q`
  ended a pipe early under `pipefail`.
- `deploy/scripts/backup.sh` failed on Linux when run by a user other than root (for example from that
  user's crontab): the files archive belonged to root and could not be made private.
