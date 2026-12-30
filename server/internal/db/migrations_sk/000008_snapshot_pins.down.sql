ALTER TABLE agents DROP COLUMN snapshot_pins_available;
ALTER TABLE snapshots DROP COLUMN pin_note;
ALTER TABLE snapshots DROP COLUMN pinned_by;
ALTER TABLE snapshots DROP COLUMN pinned_at;
