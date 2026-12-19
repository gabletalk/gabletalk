-- Custom sidebar sections: each user's own named groups of conversations.
-- A conversation sits in at most one of them (conversation_members.section_id); the rest keep the
-- built-in groups (starred, channels, direct messages). Only the owner ever reads these rows.
CREATE TABLE sidebar_sections (
  id          uuid PRIMARY KEY,
  user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name        text NOT NULL,
  position    int NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sidebar_sections_user ON sidebar_sections (user_id, position);
-- Deleting a section clears this first (bumping change_seq so other devices sync the move);
-- SET NULL only backs that up.
ALTER TABLE conversation_members ADD COLUMN section_id uuid REFERENCES sidebar_sections(id) ON DELETE SET NULL;
