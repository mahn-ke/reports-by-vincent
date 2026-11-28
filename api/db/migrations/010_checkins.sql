-- Wellness check-in created after each weigh-in (at most one per local day). Scales are 1–5:
-- fatigue, soreness, stress and hunger: 5 = worst; sleep: 5 = best.
CREATE TABLE IF NOT EXISTS checkins (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    measured_at  TIMESTAMPTZ NOT NULL,
    day          DATE NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ,
    fatigue      SMALLINT CHECK (fatigue BETWEEN 1 AND 5),
    sleep        SMALLINT CHECK (sleep BETWEEN 1 AND 5),
    soreness     SMALLINT CHECK (soreness BETWEEN 1 AND 5),
    stress       SMALLINT CHECK (stress BETWEEN 1 AND 5),
    hunger       SMALLINT CHECK (hunger BETWEEN 1 AND 5),
    waist_cm     NUMERIC(5,1),
    note         TEXT NOT NULL DEFAULT ''
);

-- Snapshot of each recommendation-engine run, so past advice stays reproducible.
CREATE TABLE IF NOT EXISTS recommendation_runs (
    id              BIGSERIAL PRIMARY KEY,
    checkin_id      UUID REFERENCES checkins(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    engine_version  TEXT NOT NULL,
    phase           TEXT NOT NULL DEFAULT '',
    result          JSONB NOT NULL
);

-- What the user did with an action card. Accepted actions hold their lever for a while.
CREATE TABLE IF NOT EXISTS recommendation_actions (
    run_id     BIGINT NOT NULL REFERENCES recommendation_runs(id) ON DELETE CASCADE,
    rec_id     TEXT NOT NULL,
    lever      TEXT NOT NULL DEFAULT '',
    decision   TEXT NOT NULL CHECK (decision IN ('accepted', 'skipped')),
    decided_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (run_id, rec_id)
);

-- Diet phases. The open phase has ended_at NULL.
CREATE TABLE IF NOT EXISTS phases (
    id          BIGSERIAL PRIMARY KEY,
    kind        TEXT NOT NULL CHECK (kind IN ('deficit', 'diet_break', 'maintenance', 'recomp')),
    started_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at    TIMESTAMPTZ,
    start_weight_kg NUMERIC(5,1)
);
CREATE UNIQUE INDEX IF NOT EXISTS phases_one_open ON phases ((ended_at IS NULL)) WHERE ended_at IS NULL;
