package mcp

// Schema uses descriptive migration IDs, independent of application releases.
const Schema = baseSchema + ServiceControlSchema + DiscoveryCheckSchema

const baseSchema = `
CREATE TABLE IF NOT EXISTS mcp_services (
 id CHAR(24) PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
 mode TEXT NOT NULL CHECK(mode IN ('public','personal')),
 endpoint TEXT NOT NULL, auth TEXT NOT NULL CHECK(auth IN ('none','bearer','header')),
 header TEXT NOT NULL DEFAULT '', credential_label TEXT NOT NULL DEFAULT '', credential_help TEXT NOT NULL DEFAULT '',
 enabled BOOLEAN NOT NULL DEFAULT false, credential TEXT NOT NULL DEFAULT '',
 version BIGINT NOT NULL DEFAULT 1, auth_version BIGINT NOT NULL DEFAULT 1,
 credential_version BIGINT NOT NULL DEFAULT 1, policy_version BIGINT NOT NULL DEFAULT 1,
 catalog JSONB NOT NULL DEFAULT '[]',
 CHECK(mode='public' OR (auth<>'none' AND credential=''))
);
CREATE TABLE IF NOT EXISTS mcp_user_services (
 user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 service_id CHAR(24) NOT NULL REFERENCES mcp_services(id) ON DELETE CASCADE,
 enabled BOOLEAN NOT NULL DEFAULT false, credential TEXT NOT NULL DEFAULT '',
 auth_version BIGINT NOT NULL, credential_version BIGINT NOT NULL DEFAULT 1,
 catalog JSONB NOT NULL DEFAULT '[]', PRIMARY KEY(user_id,service_id)
);
CREATE TABLE IF NOT EXISTS mcp_tool_policies (
 service_id CHAR(24) NOT NULL REFERENCES mcp_services(id) ON DELETE CASCADE,
 name TEXT NOT NULL, allowed BOOLEAN NOT NULL DEFAULT false,
 risk TEXT NOT NULL CHECK(risk IN ('read','write','unknown')),
 schema_digest TEXT NOT NULL DEFAULT '', PRIMARY KEY(service_id,name)
);
CREATE TABLE IF NOT EXISTS mcp_call_receipts (
 user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 id CHAR(24) NOT NULL, service_id CHAR(24) NOT NULL, tool TEXT NOT NULL,
 digest TEXT NOT NULL, status TEXT NOT NULL CHECK(status IN ('running','completed','unknown')),
 error TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL, result TEXT NOT NULL DEFAULT '',
 cancel_requested BOOLEAN NOT NULL DEFAULT false, PRIMARY KEY(user_id,id)
);
CREATE INDEX IF NOT EXISTS idx_mcp_receipt_expiry ON mcp_call_receipts(expires_at);
`

// Kept as an independent idempotent migration for instances that tested the
// first gateway schema before per-service controls were introduced.
const ServiceControlSchema = `
ALTER TABLE mcp_services
 ADD COLUMN IF NOT EXISTS timeout_seconds INTEGER NOT NULL DEFAULT 0 CHECK(timeout_seconds=0 OR timeout_seconds BETWEEN 5 AND 30),
 ADD COLUMN IF NOT EXISTS concurrency INTEGER NOT NULL DEFAULT 0 CHECK(concurrency BETWEEN 0 AND 128),
 ADD COLUMN IF NOT EXISTS daily_calls INTEGER NOT NULL DEFAULT 0 CHECK(daily_calls BETWEEN 0 AND 1000000),
 ADD COLUMN IF NOT EXISTS last_check_status TEXT NOT NULL DEFAULT 'unchecked' CHECK(last_check_status IN ('unchecked','connected','unavailable','configuration-valid')),
 ADD COLUMN IF NOT EXISTS last_checked_at TIMESTAMPTZ;
ALTER TABLE mcp_call_receipts
 ADD COLUMN IF NOT EXISTS execution_deadline TIMESTAMPTZ NOT NULL DEFAULT (now()+interval '30 seconds');
`

const DiscoveryCheckSchema = `
CREATE TABLE IF NOT EXISTS mcp_discovery_checks (
 endpoint TEXT PRIMARY KEY,
 checked_at TIMESTAMPTZ NOT NULL,
 access TEXT NOT NULL CHECK(access IN ('','anonymous','api_key','bearer','oauth'))
);
`
