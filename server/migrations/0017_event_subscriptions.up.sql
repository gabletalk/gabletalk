-- Outbound events. A subscription belongs to a bot: the server
-- POSTs signed events from the conversations the bot is a member of to the subscription URL.
-- The signing secret must be readable to sign, so it is stored encrypted with a key derived
-- from APP_ENCRYPTION_KEY (like third-party service credentials), never in plain text.
CREATE TABLE event_subscriptions (
  id            uuid PRIMARY KEY,
  bot_id        uuid NOT NULL REFERENCES bots(user_id),
  url           text NOT NULL,
  event_types   text[] NOT NULL,
  secret_enc    bytea NOT NULL,
  created_by    uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  disabled_at   timestamptz
);
CREATE INDEX event_subscriptions_bot ON event_subscriptions (bot_id);

-- One row per event and subscription; retries reuse it. No payload is kept: the job carries
-- only ids and the event body is built when it is sent. Rows are purged after 14 days.
CREATE TABLE event_deliveries (
  id                uuid PRIMARY KEY,
  subscription_id   uuid NOT NULL REFERENCES event_subscriptions(id) ON DELETE CASCADE,
  event_id          uuid NOT NULL,
  event_type        text NOT NULL,
  state             text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','delivered','failed')),
  attempts          int NOT NULL DEFAULT 0,
  last_status_code  int,
  last_error        text,
  created_at        timestamptz NOT NULL DEFAULT now(),
  finished_at       timestamptz,
  UNIQUE (subscription_id, event_id)
);
CREATE INDEX event_deliveries_sub ON event_deliveries (subscription_id, created_at DESC, id);
CREATE INDEX event_deliveries_created ON event_deliveries (created_at);
