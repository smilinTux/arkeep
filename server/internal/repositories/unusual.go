package repositories

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// openUnusual restricts a query on snapshots to the unusual ones no admin has
// reviewed yet (see internal/unusual).
func openUnusual(q *gorm.DB) *gorm.DB {
	return q.Where("snapshots.unusual <> '' AND snapshots.unusual_accepted_at IS NULL")
}

// ListUsual returns the snapshots a new snapshot s is compared with, newest
// first and at most limit: those its policy took of the same sources on the
// same destination, with a summary, that were not unusual or were accepted.
// After a change of the policy's sources the comparison starts over.
func (r *gormSnapshotRepository) ListUsual(ctx context.Context, s *db.Snapshot, limit int) ([]db.Snapshot, error) {
	if s.PolicyID == nil {
		return nil, nil
	}
	var rows []db.Snapshot
	if err := r.series(ctx, s).
		Where("sources = ? AND backup_end IS NOT NULL AND snapshot_at < ?", s.Sources, s.SnapshotAt).
		Where("(unusual = '' OR unusual_accepted_at IS NOT NULL)").
		Order("snapshot_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("snapshots: list usual: %w", err)
	}
	return rows, nil
}

// HasOpenUnusual reports whether the policy has an unusual snapshot of these
// sources, on any destination, that no admin has reviewed yet.
func (r *gormSnapshotRepository) HasOpenUnusual(ctx context.Context, policyID uuid.UUID, sources string) (bool, error) {
	var n int64
	if err := openUnusual(r.db.WithContext(ctx).Model(&db.Snapshot{})).
		Where("policy_id = ? AND sources = ?", policyID, sources).Count(&n).Error; err != nil {
		return false, fmt.Errorf("snapshots: has open unusual: %w", err)
	}
	return n > 0, nil
}

// AcceptUnusual marks the unusual snapshots of s's policy up to s as
// reviewed, on every destination, and returns how many it marked. Later ones
// stay open: whoever accepts s has not seen them.
func (r *gormSnapshotRepository) AcceptUnusual(ctx context.Context, s *db.Snapshot, at time.Time) (int64, error) {
	if s.PolicyID == nil {
		return 0, nil
	}
	res := openUnusual(r.db.WithContext(ctx).Model(&db.Snapshot{})).
		Where("policy_id = ? AND snapshot_at <= ?", *s.PolicyID, s.SnapshotAt).
		Update("unusual_accepted_at", at.UTC())
	if res.Error != nil {
		return 0, fmt.Errorf("snapshots: accept unusual: %w", res.Error)
	}
	return res.RowsAffected, nil
}

// ListUnusualPolicyIDs returns the policies with an unusual snapshot on the
// destination that no admin has reviewed yet.
func (r *gormDestinationRepository) ListUnusualPolicyIDs(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if err := openUnusual(r.db.WithContext(ctx).Model(&db.Snapshot{})).
		Where("destination_id = ? AND policy_id IS NOT NULL", id).
		Distinct("policy_id").Pluck("policy_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("destinations: list unusual policy ids: %w", err)
	}
	return ids, nil
}
