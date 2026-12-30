package repositories

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// SetPin pins the snapshot, or with a nil at unpins it, and sets who did it
// and why. Returns ErrNotFound for an unknown snapshot.
func (r *gormSnapshotRepository) SetPin(ctx context.Context, id uuid.UUID, at *time.Time, by, note string) error {
	res := r.db.WithContext(ctx).Model(&db.Snapshot{}).Where("id = ?", id).
		Updates(map[string]any{"pinned_at": at, "pinned_by": by, "pin_note": note})
	if res.Error != nil {
		return fmt.Errorf("snapshots: set pin: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ListPinnedSnapshotIDs returns the restic IDs of the destination's pinned
// snapshots, oldest first.
func (r *gormDestinationRepository) ListPinnedSnapshotIDs(ctx context.Context, id uuid.UUID) ([]string, error) {
	var ids []string
	if err := r.db.WithContext(ctx).Model(&db.Snapshot{}).
		Where("destination_id = ? AND pinned_at IS NOT NULL", id).
		Order("snapshot_at, id").Pluck("snapshot_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("destinations: list pinned snapshot ids: %w", err)
	}
	return ids, nil
}
