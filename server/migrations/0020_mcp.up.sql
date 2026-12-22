-- MCP service: employees connect their own AI apps. The server is the OAuth 2.1
-- authorization server for its own /mcp endpoint. Tokens, codes and personal tokens are
-- shown once; only their SHA-256 is stored. Nothing here holds message content.

-- A client is an AI app. kind: 'metadata' = client_id is the https URL of its Client ID
-- Metadata Document (fetched and cached); 'dynamic' = RFC 7591 registration (kept for
-- older clients); 'registered' = added by an owner (offline deployments, allowlist).
CREATE TABLE oauth_clients (
  id               uuid PRIMARY KEY,
  client_id        text NOT NULL UNIQUE,
  kind             text NOT NULL CHECK (kind IN ('metadata','dynamic','registered')),
  name             text NOT NULL,
  redirect_uris    text[] NOT NULL,
  fetched_at       timestamptz,          -- metadata documents: when last fetched
  stale_at         timestamptz,          -- metadata documents: refetch after this
  allowed          boolean NOT NULL DEFAULT false, -- on the owner's allowlist
  blocked_at       timestamptz,          -- blocked by an owner: no new grants, tokens refused
  created_by       uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  last_used_at     timestamptz
);

-- A pending authorization request, between /oauth/authorize and the consent page (10 minutes).
CREATE TABLE oauth_requests (
  id               uuid PRIMARY KEY,
  client_id        uuid NOT NULL REFERENCES oauth_clients(id) ON DELETE CASCADE,
  redirect_uri     text NOT NULL,
  state            text,
  code_challenge   text NOT NULL,
  scopes           text[] NOT NULL,
  resource         text NOT NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  expires_at       timestamptz NOT NULL
);

-- One employee's authorization of one client. Revoking it ends every token it issued.
CREATE TABLE oauth_grants (
  id               uuid PRIMARY KEY,
  client_id        uuid NOT NULL REFERENCES oauth_clients(id) ON DELETE CASCADE,
  user_id          uuid NOT NULL REFERENCES users(id),
  scopes           text[] NOT NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  last_used_at     timestamptz,
  revoked_at       timestamptz
);
CREATE INDEX oauth_grants_user ON oauth_grants (user_id) WHERE revoked_at IS NULL;
CREATE INDEX oauth_grants_client ON oauth_grants (client_id) WHERE revoked_at IS NULL;

CREATE TABLE oauth_codes (
  code_hash        bytea PRIMARY KEY,
  grant_id         uuid NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
  redirect_uri     text NOT NULL,
  code_challenge   text NOT NULL,
  resource         text NOT NULL,
  expires_at       timestamptz NOT NULL,
  used_at          timestamptz
);

-- Access tokens (1 hour) and refresh tokens (30 days, rotated on every use).
CREATE TABLE oauth_tokens (
  id               uuid PRIMARY KEY,
  grant_id         uuid NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
  kind             text NOT NULL CHECK (kind IN ('access','refresh')),
  token_hash       bytea NOT NULL UNIQUE,
  scopes           text[] NOT NULL,
  resource         text NOT NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  expires_at       timestamptz NOT NULL,
  revoked_at       timestamptz
);
CREATE INDEX oauth_tokens_grant ON oauth_tokens (grant_id);

-- Personal tokens for MCP clients without OAuth; off unless the owner turns them on.
CREATE TABLE personal_tokens (
  id               uuid PRIMARY KEY,
  user_id          uuid NOT NULL REFERENCES users(id),
  name             text NOT NULL,
  token_hash       bytea NOT NULL UNIQUE,
  scopes           text[] NOT NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  expires_at       timestamptz NOT NULL,
  last_used_at     timestamptz,
  revoked_at       timestamptz
);
CREATE INDEX personal_tokens_user ON personal_tokens (user_id) WHERE revoked_at IS NULL;

-- One row per MCP tool call: who, which app, which tool, how many items came back.
-- Never the query or any content. Kept 90 days.
CREATE TABLE mcp_calls (
  id                 bigserial PRIMARY KEY,
  at                 timestamptz NOT NULL DEFAULT now(),
  user_id            uuid NOT NULL REFERENCES users(id),
  client_id          uuid REFERENCES oauth_clients(id) ON DELETE SET NULL,
  personal_token_id  uuid REFERENCES personal_tokens(id) ON DELETE SET NULL,
  tool               text NOT NULL,
  conversation_id    uuid,
  result_count       integer NOT NULL DEFAULT 0,
  error_code         text
);
CREATE INDEX mcp_calls_user ON mcp_calls (user_id, at DESC);
CREATE INDEX mcp_calls_at ON mcp_calls (at DESC);
