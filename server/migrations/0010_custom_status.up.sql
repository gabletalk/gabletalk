-- Custom status: an emoji and a short text shown next to the user's name,
-- optionally until a given time. Expiry is evaluated on read; nothing sweeps the columns.
ALTER TABLE users
  ADD COLUMN status_emoji text NOT NULL DEFAULT '',
  ADD COLUMN status_text text NOT NULL DEFAULT '',
  ADD COLUMN status_expires_at timestamptz;
