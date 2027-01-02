package repositories

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SnapshotWithNames extends db.Snapshot with denormalised display names
// resolved via JOIN. Used by list endpoints so the GUI does not need
// separate requests to resolve policy and destination names.
type SnapshotWithNames struct {
	db.Snapshot
	PolicyName      string
	DestinationName string
	DestinationType string
	AgentID         string
	AgentName       string
	// DestinationDeleted reports that the snapshot's destination is
	// soft-deleted (its stored secrets have been wiped).
	DestinationDeleted bool
	// PolicyDeleted reports that no live policy holds the snapshot's
	// repository password: the snapshot was imported, or its policy is
	// soft-deleted.
	PolicyDeleted bool
}

// gormSnapshotRepository is the GORM implementation of SnapshotRepository.
type gormSnapshotRepository struct {
	db *gorm.DB
}

// NewSnapshotRepository returns a SnapshotRepository backed by the provided *gorm.DB.
func NewSnapshotRepository(db *gorm.DB) SnapshotRepository {
	return &gormSnapshotRepository{db: db}
}

// Create inserts a new snapshot record into the database.
// Snapshots are created after each successful backup job and represent
// a point-in-time state of the backed-up data cached from the backup engine.
func (r *gormSnapshotRepository) Create(ctx context.Context, snapshot *db.Snapshot) error {
	if err := r.db.WithContext(ctx).Create(snapshot).Error; err != nil {
		return fmt.Errorf("snapshots: create: %w", err)
	}
	return nil
}

// GetByID retrieves a snapshot by its UUID.
// Returns ErrNotFound if no record exists.
func (r *gormSnapshotRepository) GetByID(ctx context.Context, id uuid.UUID) (*db.Snapshot, error) {
	var snapshot db.Snapshot
	err := r.db.WithContext(ctx).First(&snapshot, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("snapshots: get by id: %w", err)
	}
	return &snapshot, nil
}

// GetByIDWithNames retrieves a snapshot with the same resolved names as the
// list methods. Returns ErrNotFound if no record exists.
func (r *gormSnapshotRepository) GetByIDWithNames(ctx context.Context, id uuid.UUID) (*SnapshotWithNames, error) {
	var row SnapshotWithNames
	if err := r.listWithNamesQuery(ctx).Where("snapshots.id = ?", id).Scan(&row).Error; err != nil {
		return nil, fmt.Errorf("snapshots: get by id with names: %w", err)
	}
	// Scan does not report ErrRecordNotFound — detect a missing row via zero UUID.
	if row.ID == (uuid.UUID{}) {
		return nil, ErrNotFound
	}
	return &row, nil
}

// Delete permanently removes a snapshot record by ID.
// Note: this only removes the cached record from the database — the actual
// snapshot in the backup engine must be deleted separately via the backup
// engine's forget/prune commands.
func (r *gormSnapshotRepository) Delete(ctx context.Context, id uuid.UUID) error {
	result := r.db.WithContext(ctx).Delete(&db.Snapshot{}, "id = ?", id)
	if result.Error != nil {
		return fmt.Errorf("snapshots: delete: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// listWithNamesQuery returns a base query that JOINs policies and destinations
// to resolve display names. The SELECT clause maps the joined columns to the
// SnapshotWithNames fields. All list methods share this base.
func (r *gormSnapshotRepository) listWithNamesQuery(ctx context.Context) *gorm.DB {
	return r.db.WithContext(ctx).
		Table("snapshots").
		Select(`snapshots.*,
			policies.name        AS policy_name,
			destinations.name    AS destination_name,
			destinations.type    AS destination_type,
			policies.agent_id    AS agent_id,
			agents.name          AS agent_name,
			CASE WHEN destinations.deleted_at IS NOT NULL THEN 1 ELSE 0 END AS destination_deleted,
			CASE WHEN policies.id IS NULL OR policies.deleted_at IS NOT NULL THEN 1 ELSE 0 END AS policy_deleted`).
		Joins("LEFT JOIN policies ON policies.id = snapshots.policy_id").
		Joins("LEFT JOIN destinations ON destinations.id = snapshots.destination_id").
		Joins("LEFT JOIN agents ON agents.id = policies.agent_id").
		Order("snapshots.snapshot_at DESC")
}

// List returns a paginated list of snapshots with resolved names and the total count.
func (r *gormSnapshotRepository) List(ctx context.Context, opts ListOptions) ([]SnapshotWithNames, int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&db.Snapshot{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list count: %w", err)
	}

	var rows []SnapshotWithNames
	if err := r.listWithNamesQuery(ctx).
		Limit(opts.Limit).
		Offset(opts.Offset).
		Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list: %w", err)
	}
	return rows, total, nil
}

// ListByPolicy returns a paginated list of snapshots for a given policy with resolved names.
func (r *gormSnapshotRepository) ListByPolicy(ctx context.Context, policyID uuid.UUID, opts ListOptions) ([]SnapshotWithNames, int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).
		Model(&db.Snapshot{}).
		Where("policy_id = ?", policyID).
		Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list by policy count: %w", err)
	}

	var rows []SnapshotWithNames
	if err := r.listWithNamesQuery(ctx).
		Where("snapshots.policy_id = ?", policyID).
		Limit(opts.Limit).
		Offset(opts.Offset).
		Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list by policy: %w", err)
	}
	return rows, total, nil
}

// ListByDestination returns a paginated list of snapshots for a given destination with resolved names.
func (r *gormSnapshotRepository) ListByDestination(ctx context.Context, destinationID uuid.UUID, opts ListOptions) ([]SnapshotWithNames, int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).
		Model(&db.Snapshot{}).
		Where("destination_id = ?", destinationID).
		Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list by destination count: %w", err)
	}

	var rows []SnapshotWithNames
	if err := r.listWithNamesQuery(ctx).
		Where("snapshots.destination_id = ?", destinationID).
		Limit(opts.Limit).
		Offset(opts.Offset).
		Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list by destination: %w", err)
	}
	return rows, total, nil
}

// ListSeries returns the snapshots of the same series as s, newest first and
// at most limit, with the number of snapshots in the series. A series is what
// one source keeps on one destination over time: the snapshots s's policy took
// on s's destination or, for an imported snapshot, the imported snapshots of
// the same host on that destination. s itself is part of its series.
func (r *gormSnapshotRepository) ListSeries(ctx context.Context, s *db.Snapshot, limit int) ([]db.Snapshot, int64, error) {
	var total int64
	if err := r.series(ctx, s).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: series count: %w", err)
	}
	var rows []db.Snapshot
	if err := r.series(ctx, s).Order("snapshot_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: series: %w", err)
	}
	return rows, total, nil
}

// PreviousInSeries returns the snapshot of s's series (see ListSeries) taken
// just before s, or ErrNotFound when s is the first.
func (r *gormSnapshotRepository) PreviousInSeries(ctx context.Context, s *db.Snapshot) (*db.Snapshot, error) {
	var rows []db.Snapshot
	if err := r.series(ctx, s).Where("snapshot_at < ?", s.SnapshotAt).Order("snapshot_at DESC").Limit(1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("snapshots: previous in series: %w", err)
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// series selects the snapshots of s's series.
func (r *gormSnapshotRepository) series(ctx context.Context, s *db.Snapshot) *gorm.DB {
	q := r.db.WithContext(ctx).Model(&db.Snapshot{}).Where("destination_id = ?", s.DestinationID)
	if s.PolicyID != nil {
		return q.Where("policy_id = ?", *s.PolicyID)
	}
	return q.Where("policy_id IS NULL AND hostname = ?", s.Hostname)
}

// ExistsBySnapshotIDAndDestination returns true if a snapshot with the given
// opaque snapshot ID already exists for the specified destination.
// Used to avoid creating duplicate records during bulk import.
func (r *gormSnapshotRepository) ExistsBySnapshotIDAndDestination(ctx context.Context, snapshotID string, destinationID uuid.UUID) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&db.Snapshot{}).
		Where("snapshot_id = ? AND destination_id = ?", snapshotID, destinationID).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("snapshots: exists by snapshot id: %w", err)
	}
	return count > 0, nil
}

// FillMissingSummary stores the restic summary, and the file count that comes
// with it, on the destination's record of the snapshot when the record has no
// summary yet (backup_end is NULL). A record that already has one is left
// unchanged. Returns whether a record was updated.
func (r *gormSnapshotRepository) FillMissingSummary(ctx context.Context, destinationID uuid.UUID, snapshotID string, fileCount int64, summary db.SnapshotSummary) (bool, error) {
	res := r.db.WithContext(ctx).Model(&db.Snapshot{}).
		Where("snapshot_id = ? AND destination_id = ? AND backup_end IS NULL", snapshotID, destinationID).
		Updates(map[string]any{
			"file_count":            fileCount,
			"backup_start":          summary.BackupStart,
			"backup_end":            summary.BackupEnd,
			"files_new":             summary.FilesNew,
			"files_changed":         summary.FilesChanged,
			"files_unmodified":      summary.FilesUnmodified,
			"total_bytes_processed": summary.TotalBytesProcessed,
			"data_added":            summary.DataAdded,
		})
	if res.Error != nil {
		return false, fmt.Errorf("snapshots: fill missing summary: %w", res.Error)
	}
	return res.RowsAffected > 0, nil
}

// DeleteStaleByDestination removes cached snapshot records for a destination
// whose opaque engine snapshot ID is absent from liveIDs — that is, snapshots
// the backup engine has pruned. This is how the database learns about retention
// enforcement: the engine prunes the repository and the cached records must be
// kept in sync.
//
// liveIDs must come from an UNFILTERED repository listing. A destination maps
// 1:1 to a repository, so an unfiltered listing is authoritative for every row
// carrying that destination_id; a filtered one would make this delete valid
// records belonging to other policies.
//
// Only records with snapshot_at strictly before cutoff are considered, so a
// snapshot created after the listing was taken — for instance by a concurrent
// backup from another agent writing to the same repository — is never removed.
//
// An empty liveIDs slice evicts every record before cutoff: the repository is
// taken to hold no snapshots at all. Callers that cannot trust an empty listing
// (the post-backup reconcile, where the backup just created a snapshot) must
// reject it before calling.
//
// Returns the number of records removed.
func (r *gormSnapshotRepository) DeleteStaleByDestination(
	ctx context.Context, destinationID uuid.UUID, liveIDs []string, cutoff time.Time,
) (int64, error) {
	result := r.staleQuery(ctx, destinationID, liveIDs, cutoff).Delete(&db.Snapshot{})
	if result.Error != nil {
		return 0, fmt.Errorf("snapshots: delete stale by destination: %w", result.Error)
	}
	return result.RowsAffected, nil
}

// ListStaleByDestination returns the records DeleteStaleByDestination would
// delete with the same arguments, oldest first, so that the caller can tell
// which snapshots vanished from the repository before their records go.
func (r *gormSnapshotRepository) ListStaleByDestination(
	ctx context.Context, destinationID uuid.UUID, liveIDs []string, cutoff time.Time,
) ([]db.Snapshot, error) {
	var stale []db.Snapshot
	if err := r.staleQuery(ctx, destinationID, liveIDs, cutoff).
		Order("snapshot_at ASC").
		Find(&stale).Error; err != nil {
		return nil, fmt.Errorf("snapshots: list stale by destination: %w", err)
	}
	return stale, nil
}

// staleQuery selects the records of the destination taken before cutoff whose
// snapshot is not in liveIDs, see DeleteStaleByDestination.
func (r *gormSnapshotRepository) staleQuery(ctx context.Context, destinationID uuid.UUID, liveIDs []string, cutoff time.Time) *gorm.DB {
	q := r.db.WithContext(ctx).
		Where("destination_id = ? AND snapshot_at < ?", destinationID, cutoff)
	// GORM renders NOT IN with an empty slice as NOT IN (NULL), which matches
	// no row, so the filter is only applied when there is something to keep.
	if len(liveIDs) > 0 {
		q = q.Where("snapshot_id NOT IN ?", liveIDs)
	}
	return q
}

// snapshotHostExpr is the host a snapshot was taken on: the hostname restic
// recorded, or, for a record a backup job wrote (which has no hostname), the
// host of the policy's agent. Queries using it join policies and agents (see
// joinPolicyAgent).
const snapshotHostExpr = "COALESCE(NULLIF(snapshots.hostname, ''), NULLIF(agents.hostname, ''), agents.name, '')"

// joinPolicyAgent joins the policy of each snapshot and the agent of that
// policy, for snapshotHostExpr.
func joinPolicyAgent(q *gorm.DB) *gorm.DB {
	return q.Joins("LEFT JOIN policies ON policies.id = snapshots.policy_id").
		Joins("LEFT JOIN agents ON agents.id = policies.agent_id")
}

// applySnapshotFilter adds a WHERE clause on the snapshots table for every set
// field of filter. A hostname filter needs the joins of joinPolicyAgent.
func applySnapshotFilter(q *gorm.DB, filter SnapshotFilter) *gorm.DB {
	if filter.PolicyID != nil {
		q = q.Where("snapshots.policy_id = ?", *filter.PolicyID)
	}
	if filter.NoPolicy {
		q = q.Where("snapshots.policy_id IS NULL")
	}
	if filter.DestinationID != nil {
		q = q.Where("snapshots.destination_id = ?", *filter.DestinationID)
	}
	if filter.Hostname != nil {
		q = q.Where(snapshotHostExpr+" = ?", *filter.Hostname)
	}
	if filter.Pinned {
		q = q.Where("snapshots.pinned_at IS NOT NULL")
	}
	return q
}

// ListFiltered returns a page of the snapshots matching filter, newest first.
func (r *gormSnapshotRepository) ListFiltered(ctx context.Context, filter SnapshotFilter, opts ListOptions) ([]SnapshotWithNames, int64, error) {
	var total int64
	if err := applySnapshotFilter(joinPolicyAgent(r.db.WithContext(ctx).Model(&db.Snapshot{})), filter).
		Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list filtered count: %w", err)
	}

	var rows []SnapshotWithNames
	if err := applySnapshotFilter(r.listWithNamesQuery(ctx), filter).
		Limit(opts.Limit).
		Offset(opts.Offset).
		Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("snapshots: list filtered: %w", err)
	}
	return rows, total, nil
}

// ListGroups groups the snapshots matching filter by policy and host, the
// group with the newest snapshot first. Each group counts its snapshots per
// 24 hour period over timelineDays periods from timelineFrom.
func (r *gormSnapshotRepository) ListGroups(ctx context.Context, filter SnapshotFilter, timelineFrom time.Time, timelineDays int) ([]SnapshotGroup, error) {
	type groupRow struct {
		PolicyID      *uuid.UUID
		PolicyName    string
		PolicyDeleted bool
		Hostname      string
		Count         int64
		SizeBytes     int64
		FirstAt       string
		LastAt        string
	}
	var rows []groupRow
	if err := applySnapshotFilter(r.db.WithContext(ctx).Table("snapshots"), filter).
		Select(`snapshots.policy_id AS policy_id,
			COALESCE(MAX(policies.name), '') AS policy_name,
			CASE WHEN snapshots.policy_id IS NOT NULL AND COUNT(policies.id) = 0 THEN 1
			     WHEN MAX(policies.deleted_at) IS NOT NULL THEN 1 ELSE 0 END AS policy_deleted,
			` + snapshotHostExpr + ` AS hostname,
			COUNT(*) AS count,
			COALESCE(SUM(snapshots.size_bytes), 0) AS size_bytes,
			MIN(snapshots.snapshot_at) AS first_at,
			MAX(snapshots.snapshot_at) AS last_at`).
		Joins("LEFT JOIN policies ON policies.id = snapshots.policy_id").
		Joins("LEFT JOIN agents ON agents.id = policies.agent_id").
		Group("snapshots.policy_id, " + snapshotHostExpr).
		Order("last_at DESC, hostname").
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("snapshots: list groups: %w", err)
	}

	groups := make([]SnapshotGroup, len(rows))
	index := make(map[string]int, len(rows))
	for i, row := range rows {
		first, err := parseDBTime(row.FirstAt)
		if err != nil {
			return nil, fmt.Errorf("snapshots: list groups: first_at: %w", err)
		}
		last, err := parseDBTime(row.LastAt)
		if err != nil {
			return nil, fmt.Errorf("snapshots: list groups: last_at: %w", err)
		}
		groups[i] = SnapshotGroup{
			PolicyID: row.PolicyID, PolicyName: row.PolicyName, PolicyDeleted: row.PolicyDeleted,
			Hostname: row.Hostname, Count: row.Count, SizeBytes: row.SizeBytes,
			FirstAt: first, LastAt: last, Timeline: make([]int64, timelineDays),
		}
		index[groupKey(row.PolicyID, row.Hostname)] = i
	}
	if timelineDays == 0 || len(groups) == 0 {
		return groups, nil
	}

	// The timeline reads only the snapshot times inside its window.
	var points []struct {
		PolicyID   *uuid.UUID
		Hostname   string
		SnapshotAt time.Time
	}
	end := timelineFrom.Add(time.Duration(timelineDays) * 24 * time.Hour)
	if err := applySnapshotFilter(joinPolicyAgent(r.db.WithContext(ctx).Model(&db.Snapshot{})), filter).
		Select("snapshots.policy_id, "+snapshotHostExpr+" AS hostname, snapshots.snapshot_at").
		Where("snapshots.snapshot_at >= ? AND snapshots.snapshot_at < ?", timelineFrom.UTC(), end.UTC()).
		Scan(&points).Error; err != nil {
		return nil, fmt.Errorf("snapshots: list groups timeline: %w", err)
	}
	for _, p := range points {
		i, ok := index[groupKey(p.PolicyID, p.Hostname)]
		day := int(p.SnapshotAt.Sub(timelineFrom) / (24 * time.Hour))
		if ok && day >= 0 && day < timelineDays {
			groups[i].Timeline[day]++
		}
	}
	return groups, nil
}

func groupKey(policyID *uuid.UUID, hostname string) string {
	if policyID == nil {
		return "|" + hostname
	}
	return policyID.String() + "|" + hostname
}

// parseDBTime reads a time aggregated by MIN or MAX, which drivers return as
// text (SQLite) or as a time (Postgres, formatted by the scan into a string).
func parseDBTime(v string) (time.Time, error) {
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999 -0700 MST", // time.Time.String, written by the pure Go SQLite driver
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
	} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognised time %q", v)
}

// LatestBySource returns the newest snapshot of each source of a policy on a
// destination, see SnapshotRepository.LatestBySource. The snapshot of a
// command source is told apart by the result its backup job recorded for it.
func (r *gormSnapshotRepository) LatestBySource(ctx context.Context, policyID, destinationID uuid.UUID) ([]SourceSnapshot, error) {
	ranked := r.db.WithContext(ctx).
		Table("snapshots s").
		Select(`s.snapshot_id, COALESCE(c.source_name, '') AS command_source,
			ROW_NUMBER() OVER (PARTITION BY COALESCE(c.source_name, '')
				ORDER BY CASE WHEN c.id IS NULL AND jd.status = 'failed' THEN 1 ELSE 0 END, s.snapshot_at DESC, s.id DESC) AS rn`).
		Joins(`LEFT JOIN job_destination_commands c ON c.job_id = s.job_id
			AND c.destination_id = s.destination_id AND c.snapshot_id = s.snapshot_id`).
		Joins("LEFT JOIN job_destinations jd ON jd.job_id = s.job_id AND jd.destination_id = s.destination_id").
		Where("s.policy_id = ? AND s.destination_id = ?", policyID, destinationID)

	var rows []SourceSnapshot
	if err := r.db.WithContext(ctx).
		Table("(?) AS ranked", ranked).
		Select("ranked.snapshot_id, ranked.command_source").
		Where("ranked.rn = 1").
		Order("ranked.command_source").
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("snapshots: latest by source: %w", err)
	}
	return rows, nil
}
