-- Bot accounts and API tokens. A bot is a users row with
-- kind='bot' and role='member': it reads and writes only the conversations it belongs to,
-- like any member. It has no identities row, so it can never sign in; it calls the API with
-- a token. Tokens are shown once; only their SHA-256 is stored, with the scopes they carry.
CREATE TABLE bots (
  user_id      uuid PRIMARY KEY REFERENCES users(id),
  description  text NOT NULL DEFAULT '',
  created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE bot_tokens (
  id            uuid PRIMARY KEY,
  bot_id        uuid NOT NULL REFERENCES bots(user_id),
  name          text NOT NULL,
  token_hash    bytea NOT NULL UNIQUE,
  scopes        text[] NOT NULL,
  created_by    uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz,
  revoked_at    timestamptz
);
CREATE INDEX bot_tokens_bot ON bot_tokens (bot_id);
