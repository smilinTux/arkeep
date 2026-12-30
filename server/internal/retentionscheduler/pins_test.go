package retentionscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// TestTriggerNow_Pinned: a sweep names the pinned snapshots of its own
// destination to the agent, and does not run on one that would ignore them.
func TestTriggerNow_Pinned(t *testing.T) {
	ctx := context.Background()
	e, agent, dest := heldEnv(t)
	other := e.createDestination(t, "other", func(*db.Destination) {})
	stream := &recordingStream{}
	e.agentMgr.Register(agent.ID.String(), "host", false, stream)
	pinned, plain, elsewhere := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	now := time.Now().UTC()
	for _, s := range []*db.Snapshot{
		{DestinationID: dest.ID, SnapshotID: pinned, SnapshotAt: now, PinnedAt: &now},
		{DestinationID: dest.ID, SnapshotID: plain, SnapshotAt: now},
		{DestinationID: other.ID, SnapshotID: elsewhere, SnapshotAt: now, PinnedAt: &now},
	} {
		if err := e.snaps.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	s := e.newScheduler(t)

	if _, err := s.TriggerNow(ctx, dest.ID); !errors.Is(err, ErrPinsUnsupported) {
		t.Fatalf("TriggerNow on an old agent: err = %v, want ErrPinsUnsupported", err)
	}
	if _, total, err := e.jobs.List(ctx, repositories.ListOptions{Limit: 10}); err != nil || total != 0 || len(stream.sent) != 0 {
		t.Fatalf("jobs = %d (%v), %d sent, want none", total, err, len(stream.sent))
	}

	agent.SnapshotPinsAvailable = true
	if err := e.agents.Update(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TriggerNow(ctx, dest.ID); err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	if len(stream.sent) != 1 {
		t.Fatalf("%d assignments, want 1", len(stream.sent))
	}
	var payload retentionSweepPayload
	if err := json.Unmarshal(stream.sent[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(payload.Retention.Pinned, []string{pinned}) {
		t.Errorf("pinned = %v, want only the pinned snapshot of the destination", payload.Retention.Pinned)
	}
}
