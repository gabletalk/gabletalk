-- Daily message counts on the admin dashboard filter messages by created_at across all conversations.
CREATE INDEX IF NOT EXISTS messages_created ON messages (created_at);
