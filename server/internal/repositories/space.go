package repositories

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/arkeep-io/arkeep/server/internal/space"
)

// SpaceRepository reads what the storage figures of a destination or a policy
// are computed from: the size summaries of their live snapshots and the size
// history of a destination's repository.
type SpaceRepository interface {
	// SnapshotsByDestination returns every snapshot of a destination, oldest
	// first.
	SnapshotsByDestination(ctx context.Context, destinationID uuid.UUID) ([]space.Snapshot, error)
	// SnapshotsByPolicy returns every snapshot of a policy on any destination,
	// oldest first.
	SnapshotsByPolicy(ctx context.Context, policyID uuid.UUID) ([]space.Snapshot, error)
	// SizeHistory returns a destination's size samples taken at or after
	// since, oldest first.
	SizeHistory(ctx context.Context, destinationID uuid.UUID, since time.Time) ([]space.Sample, error)
}

type gormSpaceRepository struct {
	db *gorm.DB
}

// NewSpaceRepository returns a SpaceRepository backed by the provided *gorm.DB.
func NewSpaceRepository(db *gorm.DB) SpaceRepository {
	return &gormSpaceRepository{db: db}
}

// spaceRow is one snapshot as the space query selects it. has_summary is an
// integer because SQLite has no boolean type.
type spaceRow struct {
	PolicyID            *string
	PolicyName          string
	DestinationID       string
	DestinationName     string
	SnapshotAt          time.Time
	TotalBytesProcessed int64
	DataAdded           int64
	SizeBytes           int64
	HasSummary          int
}

const spaceSelect = `
SELECT s.policy_id, COALESCE(p.name, '') AS policy_name,
       s.destination_id, COALESCE(d.name, '') AS destination_name,
       s.snapshot_at, s.total_bytes_processed, s.data_added, s.size_bytes,
       CASE WHEN s.backup_end IS NULL THEN 0 ELSE 1 END AS has_summary
FROM snapshots s
LEFT JOIN policies p ON p.id = s.policy_id
LEFT JOIN destinations d ON d.id = s.destination_id
`

func (r *gormSpaceRepository) SnapshotsByDestination(ctx context.Context, destinationID uuid.UUID) ([]space.Snapshot, error) {
	return r.snapshots(ctx, "s.destination_id = ?", destinationID)
}

func (r *gormSpaceRepository) SnapshotsByPolicy(ctx context.Context, policyID uuid.UUID) ([]space.Snapshot, error) {
	return r.snapshots(ctx, "s.policy_id = ?", policyID)
}

func (r *gormSpaceRepository) snapshots(ctx context.Context, where string, id uuid.UUID) ([]space.Snapshot, error) {
	var rows []spaceRow
	err := r.db.WithContext(ctx).
		Raw(spaceSelect+"WHERE "+where+" ORDER BY s.snapshot_at, s.id", id.String()).
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("space: list snapshots: %w", err)
	}
	snaps := make([]space.Snapshot, len(rows))
	for i, row := range rows {
		snaps[i] = space.Snapshot{
			PolicyName:      row.PolicyName,
			DestinationID:   row.DestinationID,
			DestinationName: row.DestinationName,
			At:              row.SnapshotAt.UTC(),
			LogicalBytes:    row.TotalBytesProcessed,
			DataAdded:       row.DataAdded,
			DataAddedPacked: row.SizeBytes,
			HasSummary:      row.HasSummary != 0,
		}
		if row.PolicyID != nil {
			snaps[i].PolicyID = *row.PolicyID
		}
	}
	return snaps, nil
}

func (r *gormSpaceRepository) SizeHistory(ctx context.Context, destinationID uuid.UUID, since time.Time) ([]space.Sample, error) {
	var rows []struct {
		SampledAt time.Time
		SizeBytes int64
	}
	err := r.db.WithContext(ctx).
		Table("destination_size_samples").
		Select("sampled_at, size_bytes").
		Where("destination_id = ? AND sampled_at >= ?", destinationID, since).
		Order("sampled_at").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("space: size history: %w", err)
	}
	samples := make([]space.Sample, len(rows))
	for i, row := range rows {
		samples[i] = space.Sample{At: row.SampledAt.UTC(), SizeBytes: row.SizeBytes}
	}
	return samples, nil
}
