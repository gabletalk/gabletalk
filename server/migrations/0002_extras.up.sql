-- Channels an invite adds the new member to (besides default channels).
ALTER TABLE invites ADD COLUMN channel_ids uuid[] NOT NULL DEFAULT '{}';
-- Member directory search by display name.
CREATE INDEX users_display_name_trgm ON users USING gin (display_name gin_trgm_ops);
-- Failed login tracking is in-process; nothing here.
