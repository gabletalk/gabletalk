DELETE FROM message_events WHERE kind = 'link_previews';
ALTER TABLE message_events DROP CONSTRAINT message_events_kind_check;
ALTER TABLE message_events ADD CONSTRAINT message_events_kind_check
  CHECK (kind IN ('edited','deleted','reactions','thread_summary','pinned','unpinned'));
UPDATE messages SET meta = meta - 'link_previews' WHERE meta ? 'link_previews';
DROP TABLE IF EXISTS link_previews;
