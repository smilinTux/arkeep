package retentionscheduler

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// ErrPinsUnsupported is returned when a destination has pinned snapshots and
// its maintenance agent is too old to spare them.
var ErrPinsUnsupported = errors.New("pinned snapshots need a newer maintenance agent")

// PinnedSnapshots returns the restic IDs a sweep of the destination by the
// agent must never forget. An agent that did not report the snapshot_pins
// capability would ignore them, so it gets ErrPinsUnsupported when there are
// any. Also used by the preview in the destinations API.
func PinnedSnapshots(ctx context.Context, dests repositories.DestinationRepository, agents repositories.AgentRepository, destinationID, agentID uuid.UUID) ([]string, error) {
	ids, err := dests.ListPinnedSnapshotIDs(ctx, destinationID)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	agent, err := agents.GetByID(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("failed to load retention agent %s: %w", agentID, err)
	}
	if !agent.SnapshotPinsAvailable {
		return nil, fmt.Errorf("%w: update agent %s, or unpin the snapshots", ErrPinsUnsupported, agent.Name)
	}
	return ids, nil
}
