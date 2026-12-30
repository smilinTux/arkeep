package notification

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// EventBackupUnusual: a backup succeeded but looks very different from the
// usual ones of its policy (see internal/unusual).
const EventBackupUnusual = "backup_unusual"

// UnusualBackup describes a backup that looks very different from the usual
// ones of its policy.
type UnusualBackup struct {
	PolicyID        uuid.UUID
	PolicyName      string
	DestinationName string
	// SnapshotID is the ID of the snapshot record, not restic's.
	SnapshotID uuid.UUID
	JobID      *uuid.UUID
	// Reasons are the reason codes, Found the same in plain sentences.
	Reasons []string
	Found   string
}

// NotifyBackupUnusual reports a backup that looks very different from the
// usual ones of its policy.
func (s *NotificationService) NotifyBackupUnusual(ctx context.Context, b UnusualBackup) error {
	name, dest := sanitizeHeader(b.PolicyName), sanitizeHeader(b.DestinationName)
	payload := map[string]any{
		"policy_id":        b.PolicyID.String(),
		"policy_name":      name,
		"destination_name": dest,
		"snapshot_id":      b.SnapshotID.String(),
		"reasons":          b.Reasons,
	}
	if b.JobID != nil {
		payload["job_id"] = b.JobID.String()
	}
	return s.notify(ctx, event{
		notifType: EventBackupUnusual,
		title:     fmt.Sprintf("Unusual backup: %s", name),
		body: fmt.Sprintf("The latest backup of policy \"%s\" to \"%s\" looks very different from the usual ones. %s "+
			"Check that the files are all there and were not deleted or encrypted. "+
			"Retention keeps the earlier snapshots of this policy until an admin has reviewed it.", name, dest, b.Found),
		payload: payload,
	})
}

// FormatBytes renders a size as the notifications do.
func FormatBytes(n int64) string { return formatEmailBytes(n) }
