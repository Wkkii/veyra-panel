-- Persisted login lockout: failed admin logins by source IP + username.
-- Additive only. Rows are pruned by the login path once stale; a locked row
-- carries locked_until (unix seconds), failures counts consecutive failures
-- since the last success or lock expiry.
CREATE TABLE IF NOT EXISTS login_failures (
	ip TEXT NOT NULL,
	username TEXT NOT NULL,
	failures INTEGER NOT NULL DEFAULT 0,
	locked_until INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (ip, username)
);
