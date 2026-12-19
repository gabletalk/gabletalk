ALTER TABLE conversations ALTER COLUMN change_seq SET DEFAULT nextval('change_seq_global');
ALTER TABLE conversation_members ALTER COLUMN change_seq SET DEFAULT nextval('change_seq_global');
ALTER TABLE threads ALTER COLUMN change_seq SET DEFAULT nextval('change_seq_global');
ALTER TABLE thread_members ALTER COLUMN change_seq SET DEFAULT nextval('change_seq_global');
DROP FUNCTION IF EXISTS change_seq_sync_bound();
DROP FUNCTION IF EXISTS next_change_seq();
