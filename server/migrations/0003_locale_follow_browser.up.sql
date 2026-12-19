-- An empty locale means "follow the browser or OS language".
-- Existing rows keep their value; only new accounts start empty.
ALTER TABLE users ALTER COLUMN locale SET DEFAULT '';
