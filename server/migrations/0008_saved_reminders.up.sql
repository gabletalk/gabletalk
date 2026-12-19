-- Message reminders: a saved message can carry a time to be reminded at.
-- remind_at: when to remind (NULL = no reminder). reminded_at: when the reminder went off (NULL = not yet);
-- it stays set until the item is done, removed or given a new time, and the client counts those as due.
ALTER TABLE saved_messages ADD COLUMN remind_at timestamptz, ADD COLUMN reminded_at timestamptz;
-- the sweeper's queue: reminders that have not gone off yet
CREATE INDEX saved_messages_remind ON saved_messages (remind_at) WHERE remind_at IS NOT NULL AND reminded_at IS NULL;
