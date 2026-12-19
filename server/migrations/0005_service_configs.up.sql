-- Third-party services configured by the owner in the admin console.
-- Secrets are AES-256-GCM sealed with a subkey of APP_ENCRYPTION_KEY; never stored in plaintext.

CREATE TABLE service_configs (
  kind        text PRIMARY KEY CHECK (kind ~ '^[a-z][a-z0-9_]{1,40}$'),  -- smtp; later push, ai, sso ...
  config      jsonb NOT NULL DEFAULT '{}',                                -- non-secret fields
  secrets     bytea,                                                      -- sealed JSON of secret fields
  updated_by  uuid REFERENCES users(id),
  updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE storage_backends (
  id          uuid PRIMARY KEY,
  name        text NOT NULL,
  driver      text NOT NULL CHECK (driver IN ('local','s3')),
  source      text NOT NULL CHECK (source IN ('builtin','admin','env')),
  config      jsonb NOT NULL DEFAULT '{}',
  secrets     bytea,
  is_active   boolean NOT NULL DEFAULT false,
  created_by  uuid REFERENCES users(id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
-- Exactly one backend receives new uploads.
CREATE UNIQUE INDEX storage_backends_one_active ON storage_backends ((true)) WHERE is_active;

INSERT INTO storage_backends (id, name, driver, source, is_active)
VALUES ('00000000-0000-0000-0000-000000000001', 'Local disk', 'local', 'builtin', true);

-- Existing files live on the local disk. The default keeps older binaries able to insert rows.
ALTER TABLE files ADD COLUMN backend_id uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000001'
  REFERENCES storage_backends(id);
CREATE INDEX files_backend ON files (backend_id);
