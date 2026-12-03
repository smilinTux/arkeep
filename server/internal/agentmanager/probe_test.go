package agentmanager

import (
	"context"
	"errors"
	"testing"
	"time"

	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// startDestinationProbe registers agent-1 and starts a
// RequestDestinationProbe, returning the assignment the agent was sent and
// the request's outcome.
func startDestinationProbe(t *testing.T, mgr *Manager) (*proto.JobAssignment, <-chan DestinationProbeResult) {
	t.Helper()
	stream := &captureStream{sent: make(chan *proto.JobAssignment, 1)}
	mgr.Register("agent-1", "host1", false, stream)

	results := make(chan DestinationProbeResult, 1)
	go func() {
		res, err := mgr.RequestDestinationProbe(context.Background(), "agent-1", "corr-1", []byte(`{"type":"local"}`))
		if err != nil {
			t.Errorf("RequestDestinationProbe: %v", err)
		}
		results <- res
	}()

	select {
	case a := <-stream.sent:
		return a, results
	case <-time.After(time.Second):
		t.Fatal("no probe assignment was sent to the agent")
		return nil, nil
	}
}

func TestRequestDestinationProbe_Delivered(t *testing.T) {
	mgr := newTestManager()
	a, results := startDestinationProbe(t, mgr)
	if a.Type != proto.JobType_JOB_TYPE_PROBE_DESTINATION || string(a.Payload) != `{"type":"local"}` {
		t.Fatalf("assignment = %v %q", a.Type, a.Payload)
	}

	// Another agent cannot answer, and a duplicate never blocks.
	mgr.DeliverDestinationProbe(&proto.DestinationProbeReport{AgentId: "agent-2", CorrelationId: a.JobId, Error: "spoofed"})
	mgr.DeliverDestinationProbe(&proto.DestinationProbeReport{AgentId: "agent-1", CorrelationId: a.JobId, Result: []byte(`{"backend":"local"}`)})
	mgr.DeliverDestinationProbe(&proto.DestinationProbeReport{AgentId: "agent-1", CorrelationId: a.JobId, Error: "duplicate"})

	if got := <-results; string(got.Result) != `{"backend":"local"}` || got.Err != "" {
		t.Errorf("result = %+v", got)
	}
}

// TestFailDestinationProbe covers an agent too old to know the request: it
// reports the assignment as a failed job, which ends the wait at once.
func TestFailDestinationProbe(t *testing.T) {
	mgr := newTestManager()
	a, results := startDestinationProbe(t, mgr)

	if mgr.FailDestinationProbe(a.JobId, "agent-2", "spoofed") {
		t.Error("a failure from another agent was accepted")
	}
	if !mgr.FailDestinationProbe(a.JobId, "agent-1", "unsupported job type: 11") {
		t.Fatal("the failure was not delivered")
	}
	if mgr.FailDestinationProbe(a.JobId, "agent-1", "again") {
		t.Error("a second failure found a waiter")
	}
	if got := <-results; got.Err != "unsupported job type: 11" {
		t.Errorf("result = %+v", got)
	}
}

func TestRequestDestinationProbe_AgentNotConnected(t *testing.T) {
	mgr := newTestManager()
	if _, err := mgr.RequestDestinationProbe(context.Background(), "nobody", "corr", nil); !errors.Is(err, ErrAgentNotConnected) {
		t.Errorf("err = %v, want ErrAgentNotConnected", err)
	}
}
