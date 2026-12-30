-- Migration: 000008_snapshot_pins
-- A pinned snapshot is never forgotten by a retention sweep (the "pinned"
-- field of its payload). pinned_at is when it was pinned, NULL when it is not;
-- pinned_by is the display name of who did it and pin_note why, if they said.
ALTER TABLE snapshots ADD COLUMN pinned_at TIMESTAMP;
ALTER TABLE snapshots ADD COLUMN pinned_by TEXT NOT NULL DEFAULT '';
ALTER TABLE snapshots ADD COLUMN pin_note TEXT NOT NULL DEFAULT '';
-- Whether the agent reported AgentCapabilities.snapshot_pins at its last
-- registration. Only such an agent may sweep a destination with a pinned
-- snapshot.
ALTER TABLE agents ADD COLUMN snapshot_pins_available BOOLEAN NOT NULL DEFAULT false;
