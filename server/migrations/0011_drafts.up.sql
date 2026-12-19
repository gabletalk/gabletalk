-- Drafts synced across devices. One row per user and message stream: a
-- conversation's composer (stream_id = conversation id) or a thread's (stream_id = root message id).
-- Only the owner ever reads these rows; a row whose conversation the owner can no longer read is
-- left out of GET /me/drafts and can only be deleted.
CREATE TABLE drafts (
  user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  stream_id        uuid NOT NULL,
  conversation_id  uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  root_message_id  uuid REFERENCES messages(id) ON DELETE CASCADE,  -- set for thread drafts
  body             text NOT NULL,
  updated_at       timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, stream_id),
  CHECK ((root_message_id IS NULL AND stream_id = conversation_id) OR stream_id = root_message_id)
);
