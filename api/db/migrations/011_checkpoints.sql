-- Frozen progress checkpoints: a 4-week snapshot of weight, training and nutrition, taken when the
-- weight returns to a previous level, moves 2+ kg, or every 6 weeks. The app detects and inserts
-- missing ones; existing rows are never overwritten (only "regenerate" deletes them).
CREATE TABLE IF NOT EXISTS checkpoints (
    week       DATE PRIMARY KEY,
    reason     TEXT NOT NULL,
    version    TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    snapshot   JSONB NOT NULL
);
