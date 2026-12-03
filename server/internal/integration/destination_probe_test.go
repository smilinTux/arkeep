package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// startProbe connects a fake agent and starts a destination probe on it,
// returning the agent, the correlation ID it was sent and the outcome.
func startProbe(t *testing.T) (*fakeAgent, string, <-chan agentmanager.DestinationProbeResult) {
	t.Helper()
	ts := newTestServer(t)
	agent := newFakeAgent(t, ts.addr)
	agentID := agent.register(t)
	jobs, cancel := agent.openStream(t)
	t.Cleanup(cancel)
	pollUntil(t, 3*time.Second, func() bool { return ts.agentMgr.IsConnected(agentID) })

	results := make(chan agentmanager.DestinationProbeResult, 1)
	go func() {
		res, err := ts.agentMgr.RequestDestinationProbe(context.Background(), agentID, "6f1c2b8e-0d4a-4c55-9a43-2f7d0e1b9c10", []byte(`{}`))
		if err != nil {
			res.Err = "request error: " + err.Error()
		}
		results <- res
	}()

	select {
	case a := <-jobs:
		if a.Type != proto.JobType_JOB_TYPE_PROBE_DESTINATION {
			t.Fatalf("assignment type = %v, want PROBE_DESTINATION", a.Type)
		}
		return agent, a.JobId, results
	case <-time.After(3 * time.Second):
		t.Fatal("the agent received no probe assignment")
		return nil, "", nil
	}
}

func TestDestinationProbe_ReportedOverGRPC(t *testing.T) {
	agent, corrID, results := startProbe(t)

	if _, err := agent.client.ReportDestinationProbe(context.Background(), &proto.DestinationProbeReport{
		AgentId: agent.agentID, CorrelationId: corrID, Result: []byte(`{"backend":"s3"}`),
	}); err != nil {
		t.Fatalf("ReportDestinationProbe: %v", err)
	}
	select {
	case got := <-results:
		if string(got.Result) != `{"backend":"s3"}` || got.Err != "" {
			t.Errorf("result = %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the probe result did not arrive")
	}
}

// TestDestinationProbe_OldAgentFailsFast covers an agent that predates the
// probe: it reports the unknown assignment as a failed job, which the server
// turns into the probe's error instead of rejecting it as an unknown job.
func TestDestinationProbe_OldAgentFailsFast(t *testing.T) {
	agent, corrID, results := startProbe(t)

	if _, err := agent.client.ReportJobStatus(context.Background(), &proto.JobStatusReport{
		JobId: corrID, AgentId: agent.agentID, Status: proto.JobStatus_JOB_STATUS_FAILED,
		Message: "unsupported job type: JOB_TYPE_PROBE_DESTINATION",
	}); err != nil {
		t.Fatalf("ReportJobStatus: %v", err)
	}
	select {
	case got := <-results:
		if got.Err != "unsupported job type: JOB_TYPE_PROBE_DESTINATION" {
			t.Errorf("result = %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the failure did not end the probe")
	}
}
