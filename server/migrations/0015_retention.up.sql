-- Message retention. One workspace-wide policy plus optional per-channel
-- overrides. A sweep deletes messages older than the policy for good (rows, not soft deletes)
-- and advances each stream's visible floor: every message with seq <= retention_through_seq is
-- gone (or, for a thread root that still has newer replies, emptied), so clients drop their
-- cached copies up to the floor and the server never returns them again.
--
-- A change that shortens what is kept takes effect after a grace period (effective_at); until
-- then the previous value (prev_*) applies, so a mistaken change can be undone before anything
-- is deleted.
CREATE TABLE retention_policies (
  id               serial PRIMARY KEY,
  conversation_id  uuid UNIQUE REFERENCES conversations(id) ON DELETE CASCADE,  -- NULL = the workspace policy
  keep_days        int CHECK (keep_days IS NULL OR keep_days BETWEEN 1 AND 36500),  -- NULL = keep forever
  inherit          boolean NOT NULL DEFAULT false,   -- channel row only: follow the workspace policy
  prev_keep_days   int,
  prev_inherit     boolean NOT NULL DEFAULT false,
  effective_at     timestamptz NOT NULL DEFAULT now(),
  updated_by       uuid REFERENCES users(id),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  CHECK (conversation_id IS NOT NULL OR (NOT inherit AND NOT prev_inherit))
);
CREATE UNIQUE INDEX retention_policies_workspace ON retention_policies ((true)) WHERE conversation_id IS NULL;

ALTER TABLE conversations ADD COLUMN retention_through_seq bigint NOT NULL DEFAULT 0;
ALTER TABLE threads ADD COLUMN retention_through_seq bigint NOT NULL DEFAULT 0;

-- Physically deleting a message checks every table that references it (foreign keys) and the
-- sweep deletes their rows by message_id: without these indexes each would scan the whole table.
CREATE INDEX message_events_message ON message_events (message_id);
CREATE INDEX mentions_message ON mentions (message_id);
CREATE INDEX pins_message ON pins (message_id);
CREATE INDEX saved_messages_message ON saved_messages (message_id);
CREATE INDEX drafts_root_message ON drafts (root_message_id) WHERE root_message_id IS NOT NULL;
