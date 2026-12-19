-- Custom emoji. Admins upload small images; members use them as :name: in
-- messages and reactions. The server re-encodes every upload (static images to PNG at most
-- 128x128, animated GIFs frame by frame), so what is stored and served is never the uploaded
-- file. The images are tiny and must be readable by every signed-in user, so they live in
-- PostgreSQL instead of the file store (no signed URLs, included in database backups).
CREATE TABLE custom_emoji (
  name          text PRIMARY KEY CHECK (name ~ '^[a-z0-9_-]{1,32}$'),
  content_type  text NOT NULL CHECK (content_type IN ('image/png', 'image/gif')),
  data          bytea NOT NULL,
  hash          text NOT NULL,             -- hex sha256 prefix of data; part of the image URL (cache key)
  width         int NOT NULL,
  height        int NOT NULL,
  created_by    uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);
