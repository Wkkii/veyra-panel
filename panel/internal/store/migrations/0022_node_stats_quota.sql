-- Monthly traffic quota for dashboard remaining display; 0 = unlimited.
ALTER TABLE nodes ADD COLUMN stats_quota_bytes INTEGER NOT NULL DEFAULT 0;
