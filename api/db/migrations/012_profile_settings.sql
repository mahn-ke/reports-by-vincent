-- Profile settings set on the app's settings page (e.g. sex for strength standards and target rates).
-- Key/value; a missing key falls back to the app's environment (PROFILE_SEX).
CREATE TABLE IF NOT EXISTS profile_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
