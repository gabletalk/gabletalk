-- Incremental sync pages by change_seq, which a transaction allocates
-- before it commits: a later number can commit first, and a client whose cursor moves past
-- it would never receive the earlier one. next_change_seq() allocates the number and, the
-- first time in a transaction, takes a shared transaction-level advisory lock whose key is
-- the sequence's last value read *before* allocating, so it is below every number the
-- transaction holds. The lock goes away at commit or rollback. Sync reads the smallest such
-- key (and the sequence's last value) first and returns only changes at or below it.
-- Keys have bit 62 set, apart from the hashtext() keys other advisory locks use.
CREATE FUNCTION next_change_seq() RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE
  floor_seq bigint;
BEGIN
  IF coalesce(current_setting('app.change_floor_held', true), '') = '' THEN
    SELECT last_value INTO floor_seq FROM change_seq_global;
    PERFORM pg_advisory_xact_lock_shared(floor_seq | (1::bigint << 62));
    PERFORM set_config('app.change_floor_held', 'on', true);
  END IF;
  RETURN nextval('change_seq_global');
END $$;

-- the highest change_seq a sync may return now: below every number an open transaction holds
CREATE FUNCTION change_seq_sync_bound() RETURNS bigint LANGUAGE sql STABLE AS $$
  SELECT LEAST(
    (SELECT last_value FROM change_seq_global),
    (SELECT min(((l.classid::bigint & x'3FFFFFFF'::bigint) << 32) | l.objid::bigint)
       FROM pg_locks l
      WHERE l.locktype = 'advisory' AND l.objsubid = 1
        AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
        AND l.classid::bigint >= x'40000000'::bigint AND l.classid::bigint < x'80000000'::bigint))
$$;

ALTER TABLE conversations ALTER COLUMN change_seq SET DEFAULT next_change_seq();
ALTER TABLE conversation_members ALTER COLUMN change_seq SET DEFAULT next_change_seq();
ALTER TABLE threads ALTER COLUMN change_seq SET DEFAULT next_change_seq();
ALTER TABLE thread_members ALTER COLUMN change_seq SET DEFAULT next_change_seq();
