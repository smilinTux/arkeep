package retentionscheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// heldEnv is a destination ready for a retention sweep (agent connected,
// policy attached, password known) with its external removal alert raised.
func heldEnv(t *testing.T) (*testEnv, *db.Agent, *db.Destination) {
	t.Helper()
	ctx := context.Background()
	e := newTestEnv(t)
	agent := e.createAgent(t, "retention-agent")
	e.agentMgr.Register(agent.ID.String(), "host", false, &mockStream{})
	dest := e.createDestination(t, "d", func(d *db.Destination) {
		d.RetentionEnabled = true
		d.RetentionAgentID = &agent.ID
		d.RetentionDaily = 7
	})
	policy := &db.Policy{Name: "p", AgentID: agent.ID, Schedule: "@daily", Sources: `[{"type":"directory","path":"/data"}]`, RepoPassword: "policy-pass"}
	if err := e.policies.Create(ctx, policy); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	if err := e.policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: policy.ID, DestinationID: dest.ID}); err != nil {
		t.Fatalf("attach policy: %v", err)
	}
	return e, agent, dest
}

func raiseAlert(t *testing.T, e *testEnv, destID uuid.UUID) {
	t.Helper()
	at := time.Now().UTC()
	if changed, err := e.dests.SetExternalRemovalAt(context.Background(), destID, &at); err != nil || !changed {
		t.Fatalf("SetExternalRemovalAt: changed=%v err=%v", changed, err)
	}
}

// TestTriggerNow_RetentionNotEnabled: a destination without retention says
// so, also while an alert is recorded on it (there is no hold to claim).
func TestTriggerNow_RetentionNotEnabled(t *testing.T) {
	ctx := context.Background()
	e, _, dest := heldEnv(t)
	dest.RetentionEnabled = false
	if err := e.dests.Update(ctx, dest); err != nil {
		t.Fatalf("disable retention: %v", err)
	}
	raiseAlert(t, e, dest.ID)
	s := e.newScheduler(t)

	_, err := s.TriggerNow(ctx, dest.ID)
	if !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("TriggerNow without retention: err = %v, want ErrNotEnabled", err)
	}
	if strings.Contains(err.Error(), "held") {
		t.Errorf("error %q claims a hold", err)
	}
	if _, total, err := e.jobs.List(ctx, repositories.ListOptions{Limit: 10}); err != nil || total != 0 {
		t.Fatalf("jobs created = %d (%v), want 0", total, err)
	}
}

// TestTriggerNow_HeldByExternalRemoval: while snapshots removed outside Arkeep
// are not acknowledged, no sweep is created, and once they are it runs.
func TestTriggerNow_HeldByExternalRemoval(t *testing.T) {
	ctx := context.Background()
	e, _, dest := heldEnv(t)
	raiseAlert(t, e, dest.ID)
	s := e.newScheduler(t)

	if _, err := s.TriggerNow(ctx, dest.ID); !errors.Is(err, ErrHeld) {
		t.Fatalf("TriggerNow on a held destination: err = %v, want ErrHeld", err)
	}
	if _, total, err := e.jobs.List(ctx, repositories.ListOptions{Limit: 10}); err != nil || total != 0 {
		t.Fatalf("jobs created while held = %d (%v), want 0", total, err)
	}

	if _, err := e.dests.SetExternalRemovalAt(ctx, dest.ID, nil); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if _, err := s.TriggerNow(ctx, dest.ID); err != nil {
		t.Fatalf("TriggerNow after the acknowledgement: %v", err)
	}
}

// TestStartQueued_HeldByExternalRemoval: a sweep that waited in the queue
// while the alert was raised does not start: it is closed as failed.
func TestStartQueued_HeldByExternalRemoval(t *testing.T) {
	ctx := context.Background()
	e, agent, dest := heldEnv(t)
	s := e.newScheduler(t)

	holder := &db.Job{AgentID: agent.ID, Type: "backup", Status: "running"}
	if err := e.jobs.Create(ctx, holder); err != nil {
		t.Fatalf("create holder job: %v", err)
	}
	if acquired, err := e.dests.TryAcquireBusyAll(ctx, []uuid.UUID{dest.ID}, holder.ID, db.LockShared); err != nil || !acquired {
		t.Fatalf("TryAcquireBusyAll: acquired=%v err=%v", acquired, err)
	}
	job, err := s.TriggerNow(ctx, dest.ID)
	if err != nil {
		t.Fatalf("TriggerNow on a busy destination: %v", err)
	}

	raiseAlert(t, e, dest.ID)
	if err := e.jobs.UpdateStatus(ctx, holder.ID, "succeeded", nil, nil, ""); err != nil {
		t.Fatalf("finish holder: %v", err)
	}
	e.queue.Drain(ctx)

	got, err := e.jobs.GetByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Status != "failed" || got.Error != ErrHeld.Error() {
		t.Errorf("queued sweep = %q %q, want failed with %q", got.Status, got.Error, ErrHeld.Error())
	}
	if tags, _ := e.jobs.ListRetentionTagsByJob(ctx, job.ID); len(tags) != 0 {
		t.Errorf("retention tags = %d, want none: the held sweep must not start", len(tags))
	}
}

// markUnusual records an unusual snapshot of the policy on the destination.
func markUnusual(t *testing.T, e *testEnv, policyID, destID uuid.UUID) *db.Snapshot {
	t.Helper()
	s := &db.Snapshot{PolicyID: &policyID, DestinationID: destID, SnapshotID: "odd" + policyID.String(),
		SnapshotAt: time.Now().UTC(), Unusual: `{"reasons":["files_missing"]}`}
	if err := e.snaps.Create(context.Background(), s); err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	return s
}

// TestTriggerNow_HeldByUnusualBackup: a policy with an unusual backup nobody
// reviewed is left out of the sweep, and a sweep without another policy, or
// one of the whole repository, does not run at all.
func TestTriggerNow_HeldByUnusualBackup(t *testing.T) {
	ctx := context.Background()
	e, agent, dest := heldEnv(t)
	policies, err := e.dests.ListPoliciesByDestination(ctx, dest.ID)
	if err != nil || len(policies) != 1 {
		t.Fatalf("policies = %d (%v)", len(policies), err)
	}
	odd := markUnusual(t, e, policies[0].ID, dest.ID)
	s := e.newScheduler(t)
	if _, err := s.TriggerNow(ctx, dest.ID); !errors.Is(err, ErrUnusualHeld) {
		t.Fatalf("TriggerNow: err = %v, want ErrUnusualHeld", err)
	}

	other := &db.Policy{Name: "other", AgentID: agent.ID, Schedule: "@daily", Sources: `[{"type":"directory","path":"/b"}]`, RepoPassword: "pw"}
	if err := e.policies.Create(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := e.policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: other.ID, DestinationID: dest.ID}); err != nil {
		t.Fatal(err)
	}
	tags, held, err := s.sweptTags(ctx, dest.ID, append(policies, *other))
	if err != nil || !held || len(tags) != 1 || tags[0] != "policy:"+other.ID.String() {
		t.Errorf("sweptTags = %v, held %v (%v), want only the other policy", tags, held, err)
	}

	if _, err := e.snaps.AcceptUnusual(ctx, odd, time.Now()); err != nil {
		t.Fatal(err)
	}
	if tags, held, err := s.sweptTags(ctx, dest.ID, append(policies, *other)); err != nil || held || len(tags) != 2 {
		t.Errorf("after the review: sweptTags = %v, held %v (%v), want both policies", tags, held, err)
	}
	if _, err := s.TriggerNow(ctx, dest.ID); err != nil {
		t.Errorf("TriggerNow after the review: %v", err)
	}
}
