DROP INDEX IF EXISTS files_storage_key;
DROP INDEX IF EXISTS messages_forward_of;
ALTER TABLE messages DROP COLUMN IF EXISTS forward_of;
