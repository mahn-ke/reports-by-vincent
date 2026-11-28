-- MyFitnessPal session reports keeps alive (single row). The jobs worker seeds it from MFP_COOKIE and
-- replaces it with the cookie MFP re-issues on every run, so the 30-day session never lapses.
-- source_hash is the SHA-256 of the MFP_COOKIE it was seeded from: a new secret replaces the stored session.
CREATE TABLE IF NOT EXISTS mfp_session (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    session_token TEXT NOT NULL,
    source_hash   TEXT NOT NULL,
    expires_at    TIMESTAMPTZ,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Result of the last MyFitnessPal sync, shown on the nutrition page.
CREATE TABLE IF NOT EXISTS mfp_sync_status (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    state           TEXT NOT NULL,             -- queued | running | done | failed | skipped
    message         TEXT NOT NULL DEFAULT '',
    days            INTEGER NOT NULL DEFAULT 0,
    last_success_at TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
