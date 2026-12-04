CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL);
INSERT INTO schema_version(version) SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM schema_version);
CREATE TABLE IF NOT EXISTS folders (
    id TEXT PRIMARY KEY, parent_id TEXT REFERENCES folders(id), name TEXT NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0, deleted INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS connections (
    id TEXT PRIMARY KEY, folder_id TEXT REFERENCES folders(id), name TEXT NOT NULL,
    host TEXT NOT NULL, port INTEGER NOT NULL, username TEXT NOT NULL, auth_method TEXT NOT NULL,
    secret_id TEXT, key_id TEXT, route_id TEXT, startup_command TEXT,
    keepalive_seconds INTEGER NOT NULL DEFAULT 30, connect_timeout_seconds INTEGER NOT NULL DEFAULT 10,
    compression INTEGER NOT NULL DEFAULT 0, auto_reconnect INTEGER NOT NULL DEFAULT 0,
    max_reconnect_attempts INTEGER NOT NULL DEFAULT 0, multi_connection_mode INTEGER NOT NULL DEFAULT 0,
    use_sudo INTEGER NOT NULL DEFAULT 0, sudo_secret_id TEXT,
    sort_order INTEGER NOT NULL DEFAULT 0, deleted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS proxy_profiles (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL, host TEXT NOT NULL,
    port INTEGER NOT NULL, username TEXT, secret_id TEXT
);
CREATE TABLE IF NOT EXISTS route_profiles (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, auto_select INTEGER NOT NULL DEFAULT 1,
    fixed_candidate_id TEXT, candidates_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS key_profiles (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, algorithm TEXT NOT NULL, fingerprint TEXT NOT NULL,
    public_key TEXT NOT NULL, secret_id TEXT NOT NULL, created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS secrets (
    id TEXT PRIMARY KEY, kind TEXT NOT NULL, mode TEXT NOT NULL, nonce BLOB,
    ciphertext BLOB NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS vault_meta (key TEXT PRIMARY KEY, value BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS known_hosts (
    host TEXT NOT NULL, port INTEGER NOT NULL, algorithm TEXT NOT NULL, fingerprint TEXT NOT NULL,
    trusted_at TEXT NOT NULL, PRIMARY KEY(host, port)
);
CREATE TABLE IF NOT EXISTS command_history (
    id TEXT PRIMARY KEY, connection_id TEXT, command TEXT NOT NULL,
    favorite INTEGER NOT NULL DEFAULT 0, executed_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS command_presets (
    id TEXT PRIMARY KEY, scope TEXT NOT NULL, scope_id TEXT, name TEXT NOT NULL,
    command TEXT NOT NULL, tags_json TEXT NOT NULL DEFAULT '[]', sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS tunnel_profiles (
    id TEXT PRIMARY KEY, connection_id TEXT NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL,
    bind_host TEXT NOT NULL, bind_port INTEGER NOT NULL, target_host TEXT, target_port INTEGER,
    auto_start INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS geoip_cache (ip TEXT PRIMARY KEY, payload_json TEXT NOT NULL, expires_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS transfer_history (
    task_id TEXT PRIMARY KEY, session_id TEXT NOT NULL, direction TEXT NOT NULL,
    source TEXT NOT NULL, destination TEXT NOT NULL, transferred INTEGER NOT NULL, total INTEGER NOT NULL,
    state TEXT NOT NULL, updated_at TEXT NOT NULL, viewed INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_transfer_history_updated_at ON transfer_history(updated_at DESC);
