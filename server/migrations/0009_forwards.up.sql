-- Forwarded messages: a forward is a new message whose meta.forward holds a
-- snapshot of the original; forward_of points at the original so deleting it can clear every copy.
ALTER TABLE messages ADD COLUMN forward_of uuid;
CREATE INDEX messages_forward_of ON messages (forward_of) WHERE forward_of IS NOT NULL;
-- A forward's attachments are new files rows that share the stored object: cleanup deletes the
-- object only when no other row still uses the key.
CREATE INDEX files_storage_key ON files (backend_id, storage_key);
