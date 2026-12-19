-- Saved messages: a personal "for later" list. Only the owner ever reads these rows.
-- The row outlives the message being deleted or the owner losing access; the list then shows a placeholder.
CREATE TABLE saved_messages (
  user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  message_id  uuid NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  saved_at    timestamptz NOT NULL DEFAULT now(),
  done_at     timestamptz,
  PRIMARY KEY (user_id, message_id)
);
-- the two tabs: in progress (newest saved first) and done (newest done first)
CREATE INDEX saved_messages_open ON saved_messages (user_id, saved_at DESC, message_id) WHERE done_at IS NULL;
CREATE INDEX saved_messages_done ON saved_messages (user_id, done_at DESC, message_id) WHERE done_at IS NOT NULL;
