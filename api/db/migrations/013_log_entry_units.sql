-- Units of a synced set: timed sets count seconds instead of repetitions (planks, holds); bodyweight sets
-- (wger's "Body Weight" unit) carry the weight added on top of bodyweight, which reports adds per day.
ALTER TABLE workout_log_entries ADD COLUMN IF NOT EXISTS timed BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE workout_log_entries ADD COLUMN IF NOT EXISTS bodyweight BOOLEAN NOT NULL DEFAULT false;
