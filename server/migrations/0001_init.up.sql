CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE workspace (
  id            uuid PRIMARY KEY,
  singleton     boolean NOT NULL DEFAULT true UNIQUE CHECK (singleton),  -- one workspace per deployment
  name          text NOT NULL,
  logo_file_id  uuid,                       -- runtime override; the default comes from the brand config
  settings      jsonb NOT NULL DEFAULT '{}',-- keys are the fields of /admin/settings and /admin/security (see packages/protocol/openapi.yaml)
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
  id              uuid PRIMARY KEY,
  email           citext NOT NULL UNIQUE,
  display_name    text NOT NULL,
  title           text NOT NULL DEFAULT '',
  avatar_file_id  uuid,
  timezone        text NOT NULL DEFAULT 'UTC',
  locale          text NOT NULL DEFAULT 'en',
  role            text NOT NULL CHECK (role IN ('owner','admin','member','guest')),  -- guest: V1.1
  kind            text NOT NULL DEFAULT 'human' CHECK (kind IN ('human','bot')),     -- bot: V1.1
  status          text NOT NULL CHECK (status IN ('active','deactivated')),
  must_change_password boolean NOT NULL DEFAULT false,   -- first admin, first sign-in
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  deactivated_at  timestamptz,
  anonymized_at   timestamptz                            -- when personal data was anonymized (member removal)
);

CREATE TABLE identities (                     -- users are separate from sign-in methods, leaving room for SSO later
  id             uuid PRIMARY KEY,
  user_id        uuid NOT NULL REFERENCES users(id),
  provider       text NOT NULL,               -- 'password'; later 'oidc:<name>', 'saml:<name>'
  subject        text NOT NULL,               -- lower-cased email for password
  password_hash  text,                        -- argon2id, only for provider='password'
  created_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (provider, subject)
);

CREATE TABLE sessions (
  id            uuid PRIMARY KEY,
  user_id       uuid NOT NULL REFERENCES users(id),
  token_hash    bytea NOT NULL UNIQUE,
  client        text NOT NULL CHECK (client IN ('web','desktop','mobile')),
  device_label  text NOT NULL DEFAULT '',
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_seen_at  timestamptz NOT NULL DEFAULT now(),
  expires_at    timestamptz NOT NULL,
  revoked_at    timestamptz
);
CREATE INDEX ON sessions (user_id) WHERE revoked_at IS NULL;

CREATE TABLE user_totp (
  user_id           uuid PRIMARY KEY REFERENCES users(id),
  secret_encrypted  bytea NOT NULL,
  enabled_at        timestamptz,
  last_used_step    bigint                    -- TOTP time step of the last successful check; codes at or below it are rejected (replay protection)
);
CREATE TABLE recovery_codes (
  user_id    uuid NOT NULL REFERENCES users(id),
  code_hash  bytea NOT NULL,
  used_at    timestamptz,
  PRIMARY KEY (user_id, code_hash)
);

CREATE TABLE user_prefs (
  user_id          uuid PRIMARY KEY REFERENCES users(id),
  dnd_until        timestamptz,               -- temporary do-not-disturb
  dnd_schedule     jsonb,                     -- daily time ranges, in the user's time zone
  default_notify   text NOT NULL DEFAULT 'mentions' CHECK (default_notify IN ('all','mentions','none')),
  away_manual      boolean NOT NULL DEFAULT false, -- manually set to "away" (PUT /me/presence); kept across connections
  ui               jsonb NOT NULL DEFAULT '{}' -- UI preference keys set through /me/prefs (see packages/protocol/openapi.yaml)
);

CREATE TABLE invites (
  id          uuid PRIMARY KEY,
  token_hash  bytea NOT NULL UNIQUE,
  email       citext,                         -- empty means a general invite link
  role        text NOT NULL DEFAULT 'member',
  created_by  uuid NOT NULL REFERENCES users(id),
  expires_at  timestamptz NOT NULL,
  max_uses    int NOT NULL DEFAULT 1,
  use_count   int NOT NULL DEFAULT 0,
  revoked_at  timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE password_resets (
  token_hash  bytea PRIMARY KEY,
  user_id     uuid NOT NULL REFERENCES users(id),
  expires_at  timestamptz NOT NULL,
  used_at     timestamptz
);

CREATE TABLE login_challenges (               -- password checked, 2FA not done yet; valid 5 minutes, expired rows removed by the cleanup job
  token_hash  bytea PRIMARY KEY,              -- only the hash of the challenge returned to the client is stored
  user_id     uuid NOT NULL REFERENCES users(id),
  expires_at  timestamptz NOT NULL,           -- created_at + 5 minutes
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE SEQUENCE change_seq_global;

CREATE TABLE conversations (
  id               uuid PRIMARY KEY,
  type             text NOT NULL CHECK (type IN ('public_channel','private_channel','dm','group_dm')),
  name             text,                      -- required for channels; empty for DMs and group DMs (named from the members)
  topic            text NOT NULL DEFAULT '',
  description      text NOT NULL DEFAULT '',
  dm_key           text,                      -- dm only: the two user_ids sorted and joined, so a pair of users has a single DM
  is_default       boolean NOT NULL DEFAULT false,  -- new members join automatically
  created_by       uuid REFERENCES users(id),
  archived_at      timestamptz,
  -- message stream state: per-stream seq, edit/delete event version, incremental-sync change_seq
  last_seq         bigint NOT NULL DEFAULT 0,
  event_version    bigint NOT NULL DEFAULT 0,
  change_seq       bigint NOT NULL DEFAULT nextval('change_seq_global'),
  last_message_at  timestamptz,
  member_count     int NOT NULL DEFAULT 0,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  CHECK ((type IN ('public_channel','private_channel')) = (name IS NOT NULL)),
  CHECK ((type = 'dm') = (dm_key IS NOT NULL))
);
CREATE UNIQUE INDEX conversations_channel_name ON conversations (lower(name))
  WHERE type IN ('public_channel','private_channel');
CREATE UNIQUE INDEX conversations_dm_key ON conversations (dm_key) WHERE type = 'dm';
CREATE INDEX conversations_public ON conversations (last_message_at DESC)
  WHERE type = 'public_channel' AND archived_at IS NULL;      -- channel browser

CREATE TABLE conversation_members (
  conversation_id  uuid NOT NULL REFERENCES conversations(id),
  user_id          uuid NOT NULL REFERENCES users(id),
  role             text NOT NULL DEFAULT 'member' CHECK (role IN ('member','manager')),
  joined_at        timestamptz NOT NULL DEFAULT now(),
  left_at          timestamptz,               -- left or removed; the row is kept as a tombstone for sync
  last_read_seq    bigint NOT NULL DEFAULT 0, -- floor for the unread badge, not a read receipt
  notify_level     text NOT NULL DEFAULT 'default' CHECK (notify_level IN ('default','all','mentions','none')),
  muted            boolean NOT NULL DEFAULT false,
  starred          boolean NOT NULL DEFAULT false,
  hidden           boolean NOT NULL DEFAULT false,  -- hidden from the sidebar (DMs, group DMs)
  activated_at     timestamptz NOT NULL DEFAULT now(), -- sidebar ordering
  change_seq       bigint NOT NULL DEFAULT nextval('change_seq_global'),
  PRIMARY KEY (conversation_id, user_id)
);
CREATE INDEX members_by_user ON conversation_members (user_id, change_seq);
CREATE INDEX members_active ON conversation_members (conversation_id) WHERE left_at IS NULL;

CREATE TABLE messages (
  id               uuid PRIMARY KEY,
  conversation_id  uuid NOT NULL REFERENCES conversations(id),  -- used for access checks; set on thread replies too
  stream_id        uuid NOT NULL,             -- top level = conversation_id; thread reply = root message id
  seq              bigint NOT NULL,
  sender_id        uuid REFERENCES users(id), -- empty for system messages
  sender_kind      text NOT NULL CHECK (sender_kind IN ('user','integration','system')),
  integration_id   uuid,                      -- points to incoming_webhooks when sender_kind='integration'
  client_msg_no    text,                      -- client idempotency key; unique per (sender, client_msg_no), sender = user or integration
  kind             text NOT NULL DEFAULT 'text' CHECK (kind IN ('text','system')),
  body             text NOT NULL DEFAULT '',  -- Markdown-subset source; cleared on delete
  meta             jsonb NOT NULL DEFAULT '{}', -- system message parameters, source reply id of "also send to channel", etc.
  broadcast_of     uuid,                      -- only on the top-level copy made by "also send to channel": points to the original thread reply
  edited_at        timestamptz,
  deleted_at       timestamptz,
  created_at       timestamptz NOT NULL DEFAULT now(),
  body_tsv         tsvector GENERATED ALWAYS AS (to_tsvector('simple'::regconfig, body)) STORED,
  UNIQUE (stream_id, seq)
);
CREATE UNIQUE INDEX messages_idempotency ON messages (COALESCE(sender_id, integration_id), client_msg_no)
  WHERE client_msg_no IS NOT NULL;
CREATE INDEX messages_tsv  ON messages USING gin (body_tsv);
CREATE INDEX messages_trgm ON messages USING gin (body gin_trgm_ops);
CREATE INDEX messages_conv_time ON messages (conversation_id, created_at DESC);  -- search: sort by time, filter by conversation
CREATE INDEX messages_sender ON messages (sender_id, created_at DESC);           -- search: filter by sender

CREATE TABLE threads (
  root_message_id  uuid PRIMARY KEY REFERENCES messages(id),  -- also the stream_id of the thread stream
  conversation_id  uuid NOT NULL REFERENCES conversations(id),
  last_seq         bigint NOT NULL DEFAULT 0,
  event_version    bigint NOT NULL DEFAULT 0,
  reply_count      int NOT NULL DEFAULT 0,
  last_reply_at    timestamptz,
  change_seq       bigint NOT NULL DEFAULT nextval('change_seq_global'),  -- bumped in the same transaction on a new reply or summary change ("my threads" incremental sync)
  created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX threads_change_seq ON threads (change_seq);

CREATE TABLE thread_members (                -- people who took part in or follow a thread
  root_message_id  uuid NOT NULL REFERENCES threads(root_message_id),
  user_id          uuid NOT NULL REFERENCES users(id),
  following        boolean NOT NULL DEFAULT true,
  participated     boolean NOT NULL DEFAULT false,
  last_read_seq    bigint NOT NULL DEFAULT 0,
  change_seq       bigint NOT NULL DEFAULT nextval('change_seq_global'),
  PRIMARY KEY (root_message_id, user_id)
);
CREATE INDEX thread_members_by_user ON thread_members (user_id, change_seq) WHERE following;  -- "my threads"

CREATE TABLE message_events (                -- change log of edits, deletes, reactions and thread summary updates, replayed by clients to catch up
  stream_id   uuid NOT NULL,
  version     bigint NOT NULL,
  message_id  uuid NOT NULL REFERENCES messages(id),
  kind        text NOT NULL CHECK (kind IN ('edited','deleted','reactions','thread_summary','pinned','unpinned')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (stream_id, version)
);

CREATE TABLE reactions (
  message_id  uuid NOT NULL REFERENCES messages(id),
  user_id     uuid NOT NULL REFERENCES users(id),
  emoji       text NOT NULL,                  -- character sequence of a standard emoji; custom emoji use ':name:'
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (message_id, user_id, emoji)
);

CREATE TABLE mentions (
  message_id       uuid NOT NULL REFERENCES messages(id),
  conversation_id  uuid NOT NULL,
  stream_id        uuid NOT NULL,
  seq              bigint NOT NULL,
  sender_id        uuid,                      -- sender kept here so a user's own @channel is left out of counts
  user_id          uuid,                      -- empty means @channel (applies to all members)
  kind             text NOT NULL CHECK (kind IN ('user','channel','here'))
);
CREATE INDEX mentions_user ON mentions (user_id, stream_id, seq) WHERE user_id IS NOT NULL;
CREATE INDEX mentions_channel ON mentions (stream_id, seq) WHERE kind = 'channel';
-- @here: expanded at send time into one kind='here' row per member online then (user_id set)

CREATE TABLE pins (
  conversation_id  uuid NOT NULL REFERENCES conversations(id),
  message_id       uuid NOT NULL REFERENCES messages(id),
  pinned_by        uuid NOT NULL REFERENCES users(id),
  pinned_at        timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (conversation_id, message_id)
);

CREATE TABLE files (
  id               uuid PRIMARY KEY,
  uploader_id      uuid REFERENCES users(id),
  driver           text NOT NULL CHECK (driver IN ('local','s3')),
  storage_key      text NOT NULL,
  name             text NOT NULL,
  mime             text NOT NULL,
  size_bytes       bigint NOT NULL,
  sha256           bytea NOT NULL,
  width            int, height int,
  thumb_key        text,
  status           text NOT NULL CHECK (status IN ('pending','attached','deleted')),
  purpose          text NOT NULL CHECK (purpose IN ('attachment','avatar','logo')),
                                              -- avatar, logo: readable by every signed-in member; attachment: follows the access of conversation_id
  conversation_id  uuid REFERENCES conversations(id),  -- set when a purpose='attachment' file is attached, for access checks; empty for avatar and logo
  created_at       timestamptz NOT NULL DEFAULT now(),
  attached_at      timestamptz
);
CREATE INDEX files_conv ON files (conversation_id, created_at DESC) WHERE status = 'attached';
CREATE INDEX files_pending ON files (created_at) WHERE status = 'pending';   -- cleanup job
CREATE INDEX files_name_trgm ON files USING gin (name gin_trgm_ops);         -- file name search

CREATE TABLE message_files (
  message_id  uuid NOT NULL REFERENCES messages(id),
  file_id     uuid NOT NULL REFERENCES files(id),
  position    smallint NOT NULL,
  PRIMARY KEY (message_id, file_id)
);

CREATE TABLE incoming_webhooks (
  id               uuid PRIMARY KEY,
  conversation_id  uuid NOT NULL REFERENCES conversations(id),
  name             text NOT NULL,
  token_hash       bytea NOT NULL UNIQUE,
  display_name     text NOT NULL,             -- sender name shown on the messages
  avatar_file_id   uuid,
  created_by       uuid NOT NULL REFERENCES users(id),
  created_at       timestamptz NOT NULL DEFAULT now(),
  last_used_at     timestamptz,
  revoked_at       timestamptz
);

CREATE TABLE webhook_calls (                  -- kept N days, removed by the cleanup job
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  webhook_id   uuid NOT NULL REFERENCES incoming_webhooks(id),
  at           timestamptz NOT NULL DEFAULT now(),
  status_code  int NOT NULL,
  error_code   text,
  ip_masked    text                           -- masked IP
);
CREATE INDEX ON webhook_calls (webhook_id, at DESC);

CREATE TABLE idempotency_keys (               -- Idempotency-Key of other create requests; kept 24 hours, removed by the cleanup job
  key           text NOT NULL,
  user_id       uuid NOT NULL REFERENCES users(id),
  method        text NOT NULL,
  path          text NOT NULL,
  request_hash  bytea NOT NULL,               -- hash of the request body; same key with a different body returns IDEMPOTENCY_CONFLICT
  status_code   int NOT NULL,
  response      jsonb NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, key)
);
CREATE INDEX idempotency_keys_created ON idempotency_keys (created_at);  -- cleanup job

CREATE TABLE jobs (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  kind          text NOT NULL,
  payload       jsonb NOT NULL,
  run_at        timestamptz NOT NULL DEFAULT now(),
  attempts      int NOT NULL DEFAULT 0,
  max_attempts  int NOT NULL DEFAULT 10,
  locked_until  timestamptz,
  last_error    text,
  state         text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','done','dead')),
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX jobs_ready ON jobs (run_at) WHERE state = 'queued';

CREATE TABLE audit_log (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at           timestamptz NOT NULL DEFAULT now(),
  actor_id     uuid,                          -- empty for system actions
  actor_kind   text NOT NULL CHECK (actor_kind IN ('user','system','cli')),
  action       text NOT NULL,                 -- e.g. 'user.deactivate', 'auth.login_failed', 'webhook.create'
  target_type  text, target_id text,
  result       text NOT NULL CHECK (result IN ('ok','denied','error')),
  ip_masked    text,
  details      jsonb NOT NULL DEFAULT '{}'    -- must not contain message text
);
CREATE INDEX ON audit_log (at DESC);
CREATE INDEX ON audit_log (actor_id, at DESC);
CREATE INDEX ON audit_log (action, at DESC);
-- append-only: a trigger rejects UPDATE / DELETE
CREATE FUNCTION audit_log_immutable() RETURNS trigger LANGUAGE plpgsql AS
$$ BEGIN RAISE EXCEPTION 'audit_log is append-only'; END $$;
CREATE TRIGGER audit_log_no_update BEFORE UPDATE OR DELETE ON audit_log
  FOR EACH ROW EXECUTE FUNCTION audit_log_immutable();
