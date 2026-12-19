-- Custom slash commands. A command belongs to a bot; running
-- it POSTs the caller's text, signed like outbound events, to url. Built-in commands
-- (/invite, /topic, /mute, /unmute) are code, not rows, and their names are refused here.
CREATE TABLE slash_commands (
  id           uuid PRIMARY KEY,
  bot_id       uuid NOT NULL REFERENCES bots(user_id),
  name         text NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9_-]{1,32}$'),
  description  text NOT NULL DEFAULT '',
  usage_hint   text NOT NULL DEFAULT '',
  url          text NOT NULL,
  secret_enc   bytea NOT NULL,             -- encrypted like event_subscriptions.secret_enc
  created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  disabled_at  timestamptz
);
CREATE INDEX slash_commands_bot ON slash_commands (bot_id);
