// Package unusual tells the admins when a backup looks very different from the
// usual ones of its policy: a disk that was not mounted, a database dump that
// came out empty, a folder somebody deleted, or files encrypted by malware.
// Such a backup succeeds, and without a warning retention would replace the
// good snapshots with it.
//
// Every new snapshot of a policy with a restic summary is compared with the
// latest ones of the same sources on the same destination. The comparison
// uses medians, so one odd run does not move what is usual, and leaves out
// earlier unusual snapshots until an admin accepts them. See Judge for the
// rules.
//
// An unusual snapshot is marked (Snapshot.Unusual), notified once per policy
// and sources until an admin reviews it (EventBackupUnusual), and shown on the
// dashboard. Until then retention keeps every snapshot of that policy on that
// destination.
package unusual

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/notification"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// Reasons a snapshot is unusual.
const (
	// ReasonFilesMissing: far fewer files than usual.
	ReasonFilesMissing = "files_missing"
	// ReasonSizeDropped: far less data than usual.
	ReasonSizeDropped = "size_dropped"
	// ReasonMostlyNewData: much of the data was not in the repository yet,
	// although the policy usually adds little. Encrypted files look like this.
	ReasonMostlyNewData = "mostly_new_data"
)

const (
	// historyLimit is how many earlier snapshots say what is usual.
	historyLimit = 14
	// minHistory is how many of them it takes to judge a new one.
	minHistory = 5

	// Files are missing when at least filesMissingPercent of them are gone,
	// and at least filesMissingMin files or all of them.
	filesMissingPercent = 30
	filesMissingMin     = 100
	// The size dropped when at least sizeDroppedPercent of it is gone, and at
	// least sizeDroppedMinBytes.
	sizeDroppedPercent  = 50
	sizeDroppedMinBytes = 1 << 20
	// Data is mostly new when its share is at least newDataPercent and
	// newDataFactor times the usual share, and it is at least newDataMinBytes
	// or spread over newDataMinFiles new or changed files.
	newDataPercent  = 30
	newDataFactor   = 5
	newDataMinBytes = 100 << 20
	newDataMinFiles = 100
)

// Finding is what makes a snapshot unusual. It is stored as JSON in
// Snapshot.Unusual and returned as is by the API.
type Finding struct {
	Reasons    []string `json:"reasons"`
	Files      int64    `json:"files"`
	UsualFiles int64    `json:"usual_files"`
	Bytes      int64    `json:"bytes"`
	UsualBytes int64    `json:"usual_bytes"`
	// NewDataPercent is the share of the data that was new to the repository.
	NewDataPercent      int64 `json:"new_data_percent"`
	UsualNewDataPercent int64 `json:"usual_new_data_percent"`
}

// Parse reads a finding stored in Snapshot.Unusual, nil when there is none.
func Parse(s string) *Finding {
	if s == "" {
		return nil
	}
	var f Finding
	if json.Unmarshal([]byte(s), &f) != nil {
		return nil
	}
	return &f
}

// String says what was found in plain sentences.
func (f *Finding) String() string {
	var out []string
	for _, r := range f.Reasons {
		switch r {
		case ReasonFilesMissing:
			out = append(out, fmt.Sprintf("Files: %d, usually about %d.", f.Files, f.UsualFiles))
		case ReasonSizeDropped:
			out = append(out, fmt.Sprintf("Size: %s, usually about %s.",
				notification.FormatBytes(f.Bytes), notification.FormatBytes(f.UsualBytes)))
		case ReasonMostlyNewData:
			out = append(out, fmt.Sprintf("New data: %d%%, usually about %d%%.", f.NewDataPercent, f.UsualNewDataPercent))
		}
	}
	return strings.Join(out, " ")
}

// newShare is the share of the snapshot's data that was new, in permille. The
// data added includes the folder listings, which can outweigh the data itself.
func newShare(s *db.Snapshot) int64 {
	if s.TotalBytesProcessed <= 0 {
		return 0
	}
	return min(1000, int64(float64(s.DataAdded)/float64(s.TotalBytesProcessed)*1000))
}

// median of the value of each snapshot; the lower one of the middle two.
func median(snaps []db.Snapshot, value func(*db.Snapshot) int64) int64 {
	v := make([]int64, len(snaps))
	for i := range snaps {
		v[i] = value(&snaps[i])
	}
	slices.Sort(v)
	return v[(len(v)-1)/2]
}

// Judge compares s with history, the usual snapshots before it, newest first
// (see SnapshotRepository.ListUsual). It returns nil when s looks usual, or
// when there is too little to compare with. An accepted snapshot is the new
// normal: what came before it no longer counts, and it is enough on its own.
func Judge(s *db.Snapshot, history []db.Snapshot) *Finding {
	if s.BackupEnd == nil {
		return nil
	}
	enough := minHistory
	if i := slices.IndexFunc(history, func(h db.Snapshot) bool { return h.UnusualAcceptedAt != nil }); i >= 0 {
		history, enough = history[:i+1], 1
	}
	if len(history) < enough {
		return nil
	}

	share := newShare(s)
	usualShare := median(history, newShare)
	f := &Finding{
		Files:               s.FileCount,
		UsualFiles:          median(history, func(h *db.Snapshot) int64 { return h.FileCount }),
		Bytes:               s.TotalBytesProcessed,
		UsualBytes:          median(history, func(h *db.Snapshot) int64 { return h.TotalBytesProcessed }),
		NewDataPercent:      share / 10,
		UsualNewDataPercent: usualShare / 10,
	}
	if gone := f.UsualFiles - f.Files; gone > 0 && gone*100 >= f.UsualFiles*filesMissingPercent &&
		(gone >= filesMissingMin || f.Files == 0) {
		f.Reasons = append(f.Reasons, ReasonFilesMissing)
	}
	if gone := f.UsualBytes - f.Bytes; gone >= sizeDroppedMinBytes && gone >= f.UsualBytes/100*sizeDroppedPercent {
		f.Reasons = append(f.Reasons, ReasonSizeDropped)
	}
	if share >= newDataPercent*10 && share >= usualShare*newDataFactor &&
		(s.DataAdded >= newDataMinBytes || s.FilesNew+s.FilesChanged >= newDataMinFiles) {
		f.Reasons = append(f.Reasons, ReasonMostlyNewData)
	}
	if len(f.Reasons) == 0 {
		return nil
	}
	return f
}

// policyStore and destinationStore resolve the names a notification gives.
type policyStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*db.Policy, error)
}

type destinationStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*db.Destination, error)
}

// Notifier sends the alert. Satisfied by *notification.NotificationService.
type Notifier interface {
	NotifyBackupUnusual(ctx context.Context, b notification.UnusualBackup) error
}

// Watcher judges the snapshots backups create. See the package comment.
type Watcher struct {
	policies policyStore
	dests    destinationStore
	notifier Notifier
	logger   *zap.Logger
}

// NewWatcher creates a Watcher.
func NewWatcher(policies policyStore, dests destinationStore, notifier Notifier, logger *zap.Logger) *Watcher {
	return &Watcher{policies: policies, dests: dests, notifier: notifier, logger: logger.Named("unusual")}
}

// Snapshots returns repo with Create watched: give it to the code that
// records the snapshots of backups.
func (w *Watcher) Snapshots(repo repositories.SnapshotRepository) repositories.SnapshotRepository {
	return &snapshotRepository{SnapshotRepository: repo, w: w}
}

type snapshotRepository struct {
	repositories.SnapshotRepository
	w *Watcher
}

// Create judges the snapshot of a policy, records it with the finding, then
// notifies the first finding since the last review. A failed comparison is
// logged and never keeps the snapshot from being recorded.
func (r *snapshotRepository) Create(ctx context.Context, s *db.Snapshot) error {
	finding, notify := r.judge(ctx, s)
	if err := r.SnapshotRepository.Create(ctx, s); err != nil {
		return err
	}
	if finding != nil {
		r.w.report(ctx, s, finding, notify)
	}
	return nil
}

func (r *snapshotRepository) judge(ctx context.Context, s *db.Snapshot) (finding *Finding, notify bool) {
	if s.PolicyID == nil || s.BackupEnd == nil {
		return nil, false
	}
	history, err := r.ListUsual(ctx, s, historyLimit)
	if err != nil {
		r.w.logger.Warn("cannot compare the snapshot with earlier ones", zap.String("snapshot_id", s.SnapshotID), zap.Error(err))
		return nil, false
	}
	if finding = Judge(s, history); finding == nil {
		return nil, false
	}
	stored, err := json.Marshal(finding)
	if err != nil {
		r.w.logger.Error("cannot store what is unusual about the snapshot", zap.Error(err))
		return nil, false
	}
	s.Unusual = string(stored)
	open, err := r.HasOpenUnusual(ctx, *s.PolicyID, s.Sources)
	if err != nil {
		r.w.logger.Warn("cannot tell whether the unusual backup was reported before", zap.Error(err))
	}
	return finding, !open
}

func (w *Watcher) report(ctx context.Context, s *db.Snapshot, f *Finding, notify bool) {
	log := w.logger.With(zap.String("policy_id", s.PolicyID.String()), zap.String("snapshot_id", s.SnapshotID))
	log.Warn("unusual backup", zap.Strings("reasons", f.Reasons), zap.Bool("notify", notify))
	if !notify {
		return
	}
	policy, err := w.policies.GetByID(ctx, *s.PolicyID)
	if err != nil {
		log.Error("cannot load the policy of the unusual backup", zap.Error(err))
		return
	}
	b := notification.UnusualBackup{
		PolicyID: policy.ID, PolicyName: policy.Name, SnapshotID: s.ID, JobID: s.JobID,
		Reasons: f.Reasons, Found: f.String(),
	}
	if dest, err := w.dests.GetByID(ctx, s.DestinationID); err == nil {
		b.DestinationName = dest.Name
	}
	if err := w.notifier.NotifyBackupUnusual(ctx, b); err != nil {
		log.Error("failed to notify the unusual backup", zap.Error(err))
	}
}
