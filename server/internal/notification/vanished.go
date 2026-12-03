package notification

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// External removal event types (see internal/vanished): what was removed from
// a destination's repository outside Arkeep.
const (
	// EventSnapshotsVanished: snapshots disappeared from the repository
	// without an Arkeep retention sweep or repair to remove them.
	EventSnapshotsVanished = "destination_snapshots_vanished"
	// EventRepositoryShrunk: the repository size dropped sharply without an
	// Arkeep retention sweep or repair to explain it.
	EventRepositoryShrunk = "destination_repository_shrunk"
)

// maxVanishedIDs bounds the snapshot IDs a notification lists. The count is
// always the full one.
const maxVanishedIDs = 50

// ExternalRemovalDestination is the destination an external removal
// notification is about.
type ExternalRemovalDestination struct {
	ID   uuid.UUID
	Name string
	// RetentionHeld reports that the destination's retention sweeps are held
	// until an admin acknowledges the alert.
	RetentionHeld bool
}

func (d ExternalRemovalDestination) payload() map[string]any {
	return map[string]any{
		"destination_id":   d.ID.String(),
		"destination_name": sanitizeHeader(d.Name),
		"retention_held":   d.RetentionHeld,
	}
}

// heldSentence ends the body of a notification whose alert holds retention.
func (d ExternalRemovalDestination) heldSentence() string {
	if !d.RetentionHeld {
		return ""
	}
	return " Retention on this destination is held until an admin acknowledges the alert."
}

// VanishedSnapshot is one snapshot that disappeared from a repository.
type VanishedSnapshot struct {
	// ID is restic's snapshot ID.
	ID         string
	SnapshotAt time.Time
}

// SnapshotsVanished describes snapshots that disappeared from a destination's
// repository, oldest first.
type SnapshotsVanished struct {
	Destination ExternalRemovalDestination
	Snapshots   []VanishedSnapshot
}

// shortID is the 8-character form restic prints for a snapshot ID.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (v SnapshotsVanished) payload() map[string]any {
	p := v.Destination.payload()
	ids := make([]string, 0, min(len(v.Snapshots), maxVanishedIDs))
	for i, s := range v.Snapshots {
		if i == maxVanishedIDs {
			break
		}
		ids = append(ids, s.ID)
	}
	p["count"] = len(v.Snapshots)
	p["snapshot_ids"] = ids
	p["snapshot_ids_truncated"] = len(v.Snapshots) > maxVanishedIDs
	if n := len(v.Snapshots); n > 0 {
		p["oldest_snapshot_at"] = v.Snapshots[0].SnapshotAt.UTC().Format(time.RFC3339)
		p["newest_snapshot_at"] = v.Snapshots[n-1].SnapshotAt.UTC().Format(time.RFC3339)
	}
	return p
}

// NotifySnapshotsVanished reports snapshots that disappeared from a
// destination's repository without Arkeep removing them.
func (s *NotificationService) NotifySnapshotsVanished(ctx context.Context, v SnapshotsVanished) error {
	n := len(v.Snapshots)
	if n == 0 {
		return nil
	}
	name := sanitizeHeader(v.Destination.Name)
	noun, pronoun := "snapshots", "them"
	if n == 1 {
		noun, pronoun = "snapshot", "it"
	}
	oldest := v.Snapshots[0].SnapshotAt.UTC().Format(time.RFC3339)
	newest := v.Snapshots[n-1].SnapshotAt.UTC().Format(time.RFC3339)
	taken := "taken at " + oldest
	if newest != oldest {
		taken = fmt.Sprintf("taken between %s and %s", oldest, newest)
	}
	shown := make([]string, 0, min(n, 10))
	for i, snap := range v.Snapshots {
		if i == 10 {
			break
		}
		shown = append(shown, shortID(snap.ID))
	}
	list := strings.Join(shown, ", ")
	if n > len(shown) {
		list += fmt.Sprintf(" and %d more", n-len(shown))
	}
	body := fmt.Sprintf("%d %s of destination \"%s\", %s, disappeared from the repository "+
		"without an Arkeep retention sweep or repair removing %s: %s.%s",
		n, noun, name, taken, pronoun, list, v.Destination.heldSentence())
	return s.notify(ctx, event{
		notifType: EventSnapshotsVanished,
		title:     fmt.Sprintf("Snapshots removed outside Arkeep: %s", name),
		body:      body,
		payload:   v.payload(),
	})
}

// RepositoryShrunk describes a sharp drop of a destination's repository size.
type RepositoryShrunk struct {
	Destination ExternalRemovalDestination
	// PreviousBytes is the size measured at PreviousAt, Bytes the new one.
	PreviousBytes int64
	PreviousAt    time.Time
	Bytes         int64
}

// dropPercent is the share of the previous size that is gone, rounded down.
func (r RepositoryShrunk) dropPercent() int64 {
	if r.PreviousBytes <= 0 {
		return 0
	}
	return (r.PreviousBytes - r.Bytes) * 100 / r.PreviousBytes
}

func (r RepositoryShrunk) payload() map[string]any {
	p := r.Destination.payload()
	p["previous_size_bytes"] = r.PreviousBytes
	p["previous_measured_at"] = r.PreviousAt.UTC().Format(time.RFC3339)
	p["size_bytes"] = r.Bytes
	p["drop_percent"] = r.dropPercent()
	return p
}

// NotifyRepositoryShrunk reports a sharp drop of a destination's repository
// size that no Arkeep retention sweep or repair explains.
func (s *NotificationService) NotifyRepositoryShrunk(ctx context.Context, r RepositoryShrunk) error {
	name := sanitizeHeader(r.Destination.Name)
	body := fmt.Sprintf("The repository of destination \"%s\" shrank by %d%%, from %s to %s, since %s, "+
		"without an Arkeep retention sweep or repair in between.%s",
		name, r.dropPercent(), formatEmailBytes(r.PreviousBytes), formatEmailBytes(r.Bytes), r.PreviousAt.UTC().Format(time.RFC3339),
		r.Destination.heldSentence())
	return s.notify(ctx, event{
		notifType: EventRepositoryShrunk,
		title:     fmt.Sprintf("Repository shrank outside Arkeep: %s", name),
		body:      body,
		payload:   r.payload(),
	})
}
