// Package vanished tells the admins when snapshots disappear from a
// destination's repository, or the repository shrinks sharply, without Arkeep
// having removed anything.
//
// Snapshot records are reconciled against a listing of the repository after
// every backup and retention sweep (ReportSnapshotReconcile) and by the
// snapshot sync (internal/snapshotsync); both evict the records whose snapshot
// is gone. Most evictions are Arkeep's own retention at work, but a snapshot
// can also be removed by someone running restic against the repository, a
// cron prune, or an attacker holding the storage credentials, and evicting its
// record then hides the loss. The Watcher wraps the two repository methods
// those paths write through and looks at what they remove:
//
//   - An evicted record is explained when a retention sweep of Arkeep that
//     covered one of its tags, or a repair, ran on the destination since the
//     previous listing: that sweep may have forgotten it. The record of a
//     snapshot made by an Arkeep backup stores no restic tags, only its
//     policy, so its tag is the policy:<id> tag that backup gave it (see
//     recordTags). A repository-wide sweep (its tag row is labelled
//     retention.RepositoryLabelPrefix...) covers every snapshot within the
//     destination's current host and tag filters, whatever its policy tag.
//     Any other evicted record is a snapshot removed outside Arkeep.
//   - A size measurement more than ShrinkPercent (and ShrinkMinBytes) below
//     the previous one is explained when a retention sweep, a prune or a
//     repair ran since that previous measurement. A backup never shrinks a
//     repository.
//
// An unexplained removal is notified (EventSnapshotsVanished,
// EventRepositoryShrunk), written to the audit log, and recorded on the
// destination (ExternalRemovalAt), which holds its retention sweeps until an
// admin acknowledges it: forgetting more snapshots by the usual rules right
// after an attack could make its deletions worse.
//
// The first listing of a destination (after an upgrade, or after its
// repository was reset) only sets the baseline, and a destination flagged
// ExternalPruneExpected is not watched at all.
//
// Restic does not tell the server which snapshots a forget removed, so the
// attribution is by tag and time: a snapshot removed outside Arkeep in the same
// window as an Arkeep sweep of its tag passes as Arkeep's. The window of a
// sweep closes when its forget of the tag ends: the sweep lists the
// repository after that, so a removal noticed by a later listing is not the
// sweep's (see JobRepository.RetentionTagsSweptSince).
package vanished

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/notification"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/shared/retention"
)

const (
	// ShrinkPercent is the drop of the repository size, in percent of the
	// previous measurement, above which an unexplained drop is reported.
	ShrinkPercent = 20
	// ShrinkMinBytes is the smallest drop reported, so that tiny repositories
	// do not alert on noise.
	ShrinkMinBytes = 1 << 20
	// maxAuditIDs bounds the snapshot IDs an audit entry lists.
	maxAuditIDs = 50
)

// Audit actions of the alerts. The entries are written by the server itself:
// their user is uuid.Nil and their email AuditActor.
const (
	ActionSnapshotsVanished = "destination.snapshots_vanished"
	ActionRepositoryShrunk  = "destination.repository_shrunk"
	AuditActor              = "system"
)

// Job types whose runs explain a removal. jobTypePrune is
// prunescheduler.JobType: a scheduled prune frees the space of the snapshots
// a sweep forgot, so it explains a size drop.
const (
	jobTypeRetention = "retention"
	jobTypeRepair    = "repair"
	jobTypePrune     = "prune"
)

// destinationStore is the subset of the destination repository the Watcher
// needs.
type destinationStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*db.Destination, error)
	SetSnapshotsListedAt(ctx context.Context, id uuid.UUID, at time.Time) error
	SetExternalRemovalAt(ctx context.Context, id uuid.UUID, at *time.Time) (bool, error)
}

// jobStore is the subset of the job repository the Watcher needs.
type jobStore interface {
	RetentionTagsSweptSince(ctx context.Context, destinationID uuid.UUID, since time.Time) ([]string, error)
	HasJobRunSince(ctx context.Context, jobType string, destinationID uuid.UUID, since time.Time) (bool, error)
}

// auditStore writes audit entries.
type auditStore interface {
	Create(ctx context.Context, entry *db.AuditLog) error
}

// Notifier sends the alerts. Satisfied by *notification.NotificationService.
type Notifier interface {
	NotifySnapshotsVanished(ctx context.Context, v notification.SnapshotsVanished) error
	NotifyRepositoryShrunk(ctx context.Context, r notification.RepositoryShrunk) error
}

// Watcher detects removals made outside Arkeep. See the package comment.
type Watcher struct {
	dests    destinationStore
	jobs     jobStore
	audit    auditStore
	notifier Notifier
	logger   *zap.Logger
	now      func() time.Time
}

// NewWatcher creates a Watcher.
func NewWatcher(dests destinationStore, jobs jobStore, audit auditStore, notifier Notifier, logger *zap.Logger) *Watcher {
	return &Watcher{
		dests:    dests,
		jobs:     jobs,
		audit:    audit,
		notifier: notifier,
		logger:   logger.Named("vanished"),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// Snapshots returns repo with DeleteStaleByDestination watched: give it to
// the code that reconciles snapshot records with a repository listing.
func (w *Watcher) Snapshots(repo repositories.SnapshotRepository) repositories.SnapshotRepository {
	return &snapshotRepository{SnapshotRepository: repo, w: w}
}

// Destinations returns repo with UpdateRepoSize watched: give it to the code
// that records repository sizes.
func (w *Watcher) Destinations(repo repositories.DestinationRepository) repositories.DestinationRepository {
	return &destinationRepository{DestinationRepository: repo, w: w}
}

type snapshotRepository struct {
	repositories.SnapshotRepository
	w *Watcher
}

// DeleteStaleByDestination evicts the stale records as the wrapped repository
// does, then checks whether their snapshots were removed by Arkeep. The
// listing is authoritative (see the wrapped method), so its cutoff becomes the
// destination's latest listing time.
func (r *snapshotRepository) DeleteStaleByDestination(ctx context.Context, destinationID uuid.UUID, liveIDs []string, cutoff time.Time) (int64, error) {
	stale, listErr := r.ListStaleByDestination(ctx, destinationID, liveIDs, cutoff)
	n, err := r.SnapshotRepository.DeleteStaleByDestination(ctx, destinationID, liveIDs, cutoff)
	if err != nil {
		return n, err
	}
	if listErr != nil {
		r.w.logger.Warn("cannot check the evicted snapshot records for removals outside Arkeep",
			zap.String("destination_id", destinationID.String()), zap.Error(listErr))
		return n, nil
	}
	r.w.Listed(ctx, destinationID, stale, cutoff)
	return n, nil
}

type destinationRepository struct {
	repositories.DestinationRepository
	w *Watcher
}

// UpdateRepoSize records the size as the wrapped repository does, then checks
// it against the previous measurement.
func (r *destinationRepository) UpdateRepoSize(ctx context.Context, id uuid.UUID, sizeBytes int64, at time.Time) error {
	before, getErr := r.GetByID(ctx, id)
	if err := r.DestinationRepository.UpdateRepoSize(ctx, id, sizeBytes, at); err != nil {
		return err
	}
	if getErr != nil {
		r.w.logger.Warn("cannot check the repository size for removals outside Arkeep",
			zap.String("destination_id", id.String()), zap.Error(getErr))
		return nil
	}
	r.w.Sized(ctx, before, sizeBytes)
	return nil
}

// Listed handles the evicted records of one reconcile of the destination's
// snapshot records against a repository listing taken at listedAt.
func (w *Watcher) Listed(ctx context.Context, destinationID uuid.UUID, evicted []db.Snapshot, listedAt time.Time) {
	log := w.logger.With(zap.String("destination_id", destinationID.String()))
	dest, err := w.dests.GetByID(ctx, destinationID)
	if err != nil {
		log.Warn("cannot load the destination to check for removals outside Arkeep", zap.Error(err))
		return
	}
	previous := dest.SnapshotsListedAt
	if err := w.dests.SetSnapshotsListedAt(ctx, destinationID, listedAt); err != nil {
		log.Warn("failed to record the snapshot listing time", zap.Error(err))
	}
	if len(evicted) == 0 {
		return
	}
	if previous == nil {
		log.Info("first snapshot listing of this destination, not checking its evicted records", zap.Int("evicted", len(evicted)))
		return
	}
	if dest.ExternalPruneExpected {
		log.Info("snapshots removed outside Arkeep, as expected for this destination", zap.Int("evicted", len(evicted)))
		return
	}

	unexplained, err := w.unexplained(ctx, dest, evicted, *previous)
	if err != nil {
		log.Warn("cannot tell whether the evicted records were removed by Arkeep", zap.Error(err))
		return
	}
	if len(unexplained) == 0 {
		return
	}

	held := w.raise(ctx, dest)
	snaps := make([]notification.VanishedSnapshot, len(unexplained))
	ids := make([]string, 0, min(len(unexplained), maxAuditIDs))
	for i, s := range unexplained {
		snaps[i] = notification.VanishedSnapshot{ID: s.SnapshotID, SnapshotAt: s.SnapshotAt}
		if i < maxAuditIDs {
			ids = append(ids, s.SnapshotID)
		}
	}
	log.Warn("snapshots removed outside Arkeep",
		zap.Int("count", len(unexplained)),
		zap.Strings("snapshot_ids", ids),
		zap.Bool("retention_held", held),
	)
	w.writeAudit(ctx, ActionSnapshotsVanished, dest.ID, map[string]any{
		"name":           dest.Name,
		"count":          len(unexplained),
		"snapshot_ids":   ids,
		"retention_held": held,
	})
	if err := w.notifier.NotifySnapshotsVanished(ctx, notification.SnapshotsVanished{
		Destination: notification.ExternalRemovalDestination{ID: dest.ID, Name: dest.Name, RetentionHeld: held},
		Snapshots:   snaps,
	}); err != nil {
		log.Error("failed to notify snapshots removed outside Arkeep", zap.Error(err))
	}
}

// unexplained returns the evicted records that no Arkeep retention sweep or
// repair since the previous listing accounts for, in the order given.
func (w *Watcher) unexplained(ctx context.Context, dest *db.Destination, evicted []db.Snapshot, since time.Time) ([]db.Snapshot, error) {
	destID := dest.ID
	repaired, err := w.jobs.HasJobRunSince(ctx, jobTypeRepair, destID, since)
	if err != nil {
		return nil, err
	}
	if repaired {
		// A repair can forget damaged snapshots, any of them.
		return nil, nil
	}
	tags, err := w.jobs.RetentionTagsSweptSince(ctx, destID, since)
	if err != nil {
		return nil, err
	}
	swept := make(map[string]bool, len(tags))
	var inRepositorySweep func(db.Snapshot) bool
	for _, t := range tags {
		if strings.HasPrefix(t, retention.RepositoryLabelPrefix) {
			inRepositorySweep = repositorySweepScope(dest)
			continue
		}
		swept[t] = true
	}
	var out []db.Snapshot
	for _, s := range evicted {
		if sweptAny(recordTags(s), swept) || (inRepositorySweep != nil && inRepositorySweep(s)) {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

// repositorySweepScope returns whether a snapshot record is within the scope
// of the destination's repository-wide retention sweep: of one of its hosts
// and carrying one of its tags, for the filters that are set. It reads the
// destination's current filters, which are those of the sweep unless an
// admin changed them since. Filters that cannot be decoded put every snapshot
// in scope: the sweep did run, and a false alert would hold retention. So does
// a host filter on a record whose host is unknown: the record of an Arkeep
// backup stores no host (see recordTags for its tags), and its snapshot
// carries the host of the agent that made it.
func repositorySweepScope(dest *db.Destination) func(db.Snapshot) bool {
	hosts, tags, err := destutil.RetentionFilters(dest)
	if err != nil {
		return func(db.Snapshot) bool { return true }
	}
	filterTags := make(map[string]bool, len(tags))
	for _, t := range tags {
		filterTags[t] = true
	}
	return func(s db.Snapshot) bool {
		if len(hosts) > 0 && s.Hostname != "" && !slices.Contains(hosts, s.Hostname) {
			return false
		}
		return len(filterTags) == 0 || sweptAny(recordTags(s), filterTags)
	}
}

// recordTags returns the restic tags of the snapshot a record stands for. A
// record written by a backup run (createSnapshotRecord in the gRPC server)
// stores no tags, "[]", but its policy: that backup tagged the snapshot
// policy:<id>, the tag the retention sweeps of the policy cover (see
// retentionscheduler.buildTags). Without it, every snapshot a sweep forgot by
// its keep rules would be reported as removed outside Arkeep. A record from
// the snapshot sync (an imported snapshot) carries restic's own tags.
func recordTags(s db.Snapshot) []string {
	var tags []string
	if err := json.Unmarshal([]byte(s.Tags), &tags); err != nil {
		tags = nil
	}
	if s.PolicyID != nil {
		tags = append(tags, "policy:"+s.PolicyID.String())
	}
	return tags
}

// sweptAny reports whether one of the tags of a snapshot record was swept: a
// sweep only forgets the snapshots carrying its tag.
func sweptAny(tags []string, swept map[string]bool) bool {
	for _, t := range tags {
		if swept[t] {
			return true
		}
	}
	return false
}

// Sized handles a new size measurement of the destination's repository;
// before is the destination as it was before the measurement was recorded.
func (w *Watcher) Sized(ctx context.Context, before *db.Destination, sizeBytes int64) {
	if before.SnapshotsListedAt == nil || before.ExternalPruneExpected ||
		before.RepoSizeUpdatedAt == nil || before.RepoSizeBytes <= 0 {
		return
	}
	drop := before.RepoSizeBytes - sizeBytes
	if drop < ShrinkMinBytes || drop*100 <= before.RepoSizeBytes*ShrinkPercent {
		return
	}
	log := w.logger.With(zap.String("destination_id", before.ID.String()))
	since := *before.RepoSizeUpdatedAt
	for _, jobType := range []string{jobTypeRetention, jobTypePrune, jobTypeRepair} {
		ran, err := w.jobs.HasJobRunSince(ctx, jobType, before.ID, since)
		if err != nil {
			log.Warn("cannot tell whether the repository shrank because of Arkeep", zap.Error(err))
			return
		}
		if ran {
			return
		}
	}

	held := w.raise(ctx, before)
	log.Warn("repository shrank outside Arkeep",
		zap.Int64("previous_size_bytes", before.RepoSizeBytes),
		zap.Int64("size_bytes", sizeBytes),
		zap.Bool("retention_held", held),
	)
	w.writeAudit(ctx, ActionRepositoryShrunk, before.ID, map[string]any{
		"name":                before.Name,
		"previous_size_bytes": before.RepoSizeBytes,
		"size_bytes":          sizeBytes,
		"retention_held":      held,
	})
	if err := w.notifier.NotifyRepositoryShrunk(ctx, notification.RepositoryShrunk{
		Destination:   notification.ExternalRemovalDestination{ID: before.ID, Name: before.Name, RetentionHeld: held},
		PreviousBytes: before.RepoSizeBytes,
		PreviousAt:    *before.RepoSizeUpdatedAt,
		Bytes:         sizeBytes,
	}); err != nil {
		log.Error("failed to notify a repository shrunk outside Arkeep", zap.Error(err))
	}
}

// raise records the alert on the destination, which holds its retention
// sweeps, and reports whether they are held: whether the destination runs
// retention sweeps at all.
func (w *Watcher) raise(ctx context.Context, dest *db.Destination) bool {
	at := w.now()
	if _, err := w.dests.SetExternalRemovalAt(ctx, dest.ID, &at); err != nil {
		w.logger.Error("failed to record the external removal alert",
			zap.String("destination_id", dest.ID.String()), zap.Error(err))
		return false
	}
	return dest.RetentionEnabled && !dest.AppendOnly
}

// writeAudit writes an audit entry on behalf of the server.
func (w *Watcher) writeAudit(ctx context.Context, action string, destID uuid.UUID, details map[string]any) {
	detailsJSON, _ := json.Marshal(details)
	if err := w.audit.Create(ctx, &db.AuditLog{
		UserID:       uuid.Nil,
		UserEmail:    AuditActor,
		Action:       action,
		ResourceType: "destination",
		ResourceID:   destID.String(),
		Details:      string(detailsJSON),
	}); err != nil {
		w.logger.Error("audit log write failed", zap.String("action", action), zap.Error(err))
	}
}
