-- Health of each data source, so reports can tell the user when one needs them (log in again, reconnect …).
-- One row per source: garmin | myfitnesspal | wger | fitx.
CREATE TABLE IF NOT EXISTS source_status (
    source           TEXT PRIMARY KEY,
    state            TEXT NOT NULL DEFAULT 'ok',   -- ok | needs_action | error
    reason           TEXT NOT NULL DEFAULT '',     -- session_expired | mfa_required | bad_credentials | reconnect | rate_limited | stale | error
    message          TEXT NOT NULL DEFAULT '',
    since            TIMESTAMPTZ NOT NULL DEFAULT NOW(), -- when the current state began
    last_success_at  TIMESTAMPTZ,
    last_notified_at TIMESTAMPTZ,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
