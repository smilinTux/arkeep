package repositories

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// SetSnapshotsListedAt records the time of the latest repository listing the
// destination's snapshot records were reconciled against, see
// DestinationRepository.SetSnapshotsListedAt. The column is read-only for GORM
// and written here only, with plain SQL that also leaves updated_at alone: a
// listing is not an edit.
func (r *gormDestinationRepository) SetSnapshotsListedAt(ctx context.Context, id uuid.UUID, at time.Time) error {
	if err := r.db.WithContext(ctx).Exec(
		`UPDATE destinations SET snapshots_listed_at = ?
		 WHERE id = ? AND (snapshots_listed_at IS NULL OR snapshots_listed_at < ?)`,
		at.UTC(), id, at.UTC(),
	).Error; err != nil {
		return fmt.Errorf("destinations: set snapshots listed at: %w", err)
	}
	return nil
}

// SetExternalRemovalAt records or clears the external removal alert of the
// destination, see DestinationRepository.SetExternalRemovalAt. Recording only
// writes where no alert is recorded yet and clearing only where one is, so
// that two concurrent writers cannot both report the change.
func (r *gormDestinationRepository) SetExternalRemovalAt(ctx context.Context, id uuid.UUID, at *time.Time) (bool, error) {
	gdb := r.db.WithContext(ctx)
	var err error
	var changed int64
	if at != nil {
		res := gdb.Exec(`UPDATE destinations SET external_removal_at = ?
			WHERE id = ? AND deleted_at IS NULL AND external_removal_at IS NULL`, at.UTC(), id)
		err, changed = res.Error, res.RowsAffected
	} else {
		res := gdb.Exec(`UPDATE destinations SET external_removal_at = NULL
			WHERE id = ? AND external_removal_at IS NOT NULL`, id)
		err, changed = res.Error, res.RowsAffected
	}
	if err != nil {
		return false, fmt.Errorf("destinations: set external removal at: %w", err)
	}
	return changed > 0, nil
}

// SetExternalPruneExpected sets whether the destination's repository is pruned
// outside Arkeep on purpose. Returns ErrNotFound if the destination does not
// exist.
func (r *gormDestinationRepository) SetExternalPruneExpected(ctx context.Context, id uuid.UUID, expected bool) error {
	var exists int64
	gdb := r.db.WithContext(ctx)
	if err := gdb.Model(&db.Destination{}).Where("id = ?", id).Count(&exists).Error; err != nil {
		return fmt.Errorf("destinations: set external prune expected: %w", err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	if err := gdb.Exec(`UPDATE destinations SET external_prune_expected = ? WHERE id = ?`, expected, id).Error; err != nil {
		return fmt.Errorf("destinations: set external prune expected: %w", err)
	}
	return nil
}

// RetentionTagsSweptSince returns the distinct tags swept on the destination
// by retention jobs whose forget of that tag had not ended before since, see
// JobRepository.RetentionTagsSweptSince. A tag row exists only once its sweep
// was dispatched, so the jobs still waiting in the queue add none.
//
// The agent reports each tag's forget as it ends (its ended_at), before it
// lists the repository for the reconcile of the same job. So the listing
// that follows a sweep already shows what the sweep removed, and a snapshot
// that vanishes after that listing is not the sweep's doing, even though the
// job itself ends later. A tag without an end of its own (still running, or
// an agent that did not report it) falls back to the end of its job.
func (r *gormJobRepository) RetentionTagsSweptSince(ctx context.Context, destinationID uuid.UUID, since time.Time) ([]string, error) {
	var tags []string
	if err := r.db.WithContext(ctx).
		Model(&db.JobRetentionTag{}).
		Joins("INNER JOIN jobs ON jobs.id = job_retention_tags.job_id").
		Where(`job_retention_tags.destination_id = ? AND jobs.type = ? AND (
			(job_retention_tags.ended_at IS NOT NULL AND job_retention_tags.ended_at >= ?) OR
			(job_retention_tags.ended_at IS NULL AND (jobs.ended_at IS NULL OR jobs.ended_at >= ?)))`,
			destinationID, "retention", since.UTC(), since.UTC()).
		Distinct("job_retention_tags.tag").
		Order("job_retention_tags.tag").
		Pluck("job_retention_tags.tag", &tags).Error; err != nil {
		return nil, fmt.Errorf("jobs: retention tags swept since: %w", err)
	}
	return tags, nil
}

// HasJobRunSince reports whether a job of jobType ran against the destination
// at some point after since, see JobRepository.HasJobRunSince.
func (r *gormJobRepository) HasJobRunSince(ctx context.Context, jobType string, destinationID uuid.UUID, since time.Time) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&db.JobDestination{}).
		Joins("INNER JOIN jobs ON jobs.id = job_destinations.job_id").
		Where("jobs.type = ? AND job_destinations.destination_id = ? AND jobs.status NOT IN ? AND (jobs.ended_at IS NULL OR jobs.ended_at >= ?)",
			jobType, destinationID, []string{"pending", "waiting"}, since.UTC()).
		Limit(1).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("jobs: has %s job run since: %w", jobType, err)
	}
	return count > 0, nil
}
