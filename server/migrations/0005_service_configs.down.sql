ALTER TABLE files DROP COLUMN IF EXISTS backend_id;
DROP TABLE IF EXISTS storage_backends;
DROP TABLE IF EXISTS service_configs;
