-- Link previews. The server fetches the title, description and site name of
-- links in a message and stores them in messages.meta.link_previews. This table only caches
-- fetches by URL so the same link is not fetched again for a while; it holds public web page
-- text, never message content, and old rows are pruned by the hourly cleanup.
CREATE TABLE link_previews (
  url_hash     bytea PRIMARY KEY,          -- sha256(url)
  url          text NOT NULL,
  ok           boolean NOT NULL,           -- false: blocked, failed or nothing to show
  title        text NOT NULL DEFAULT '',
  description  text NOT NULL DEFAULT '',
  site_name    text NOT NULL DEFAULT '',
  fetched_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX link_previews_fetched ON link_previews (fetched_at);
-- Writing previews into a message bumps the stream's event_version like any other change.
ALTER TABLE message_events DROP CONSTRAINT message_events_kind_check;
ALTER TABLE message_events ADD CONSTRAINT message_events_kind_check
  CHECK (kind IN ('edited','deleted','reactions','thread_summary','pinned','unpinned','link_previews'));
