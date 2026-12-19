DROP INDEX IF EXISTS saved_messages_remind;
ALTER TABLE saved_messages DROP COLUMN IF EXISTS remind_at, DROP COLUMN IF EXISTS reminded_at;
