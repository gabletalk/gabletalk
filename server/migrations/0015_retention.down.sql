DROP INDEX IF EXISTS drafts_root_message;
DROP INDEX IF EXISTS saved_messages_message;
DROP INDEX IF EXISTS pins_message;
DROP INDEX IF EXISTS mentions_message;
DROP INDEX IF EXISTS message_events_message;
ALTER TABLE threads DROP COLUMN IF EXISTS retention_through_seq;
ALTER TABLE conversations DROP COLUMN IF EXISTS retention_through_seq;
DROP TABLE IF EXISTS retention_policies;
