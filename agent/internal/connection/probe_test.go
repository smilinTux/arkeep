package connection

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"

	"github.com/arkeep-io/arkeep/agent/internal/executor"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// probeClient is a fakeAgentClient that also records destination probe
// reports.
type probeClient struct {
	fakeAgentClient
	probes chan *proto.DestinationProbeReport
}

func (c *probeClient) ReportDestinationProbe(_ context.Context, r *proto.DestinationProbeReport, _ ...grpc.CallOption) (*proto.DestinationProbeResponse, error) {
	c.probes <- r
	return &proto.DestinationProbeResponse{Ok: true}, nil
}

// TestJobStreamLoop_ProbeDestination checks that a probe request is answered
// through ReportDestinationProbe under its correlation id, and is not queued
// or reported as a job.
func TestJobStreamLoop_ProbeDestination(t *testing.T) {
	client := &probeClient{
		fakeAgentClient: fakeAgentClient{stream: &fakeJobStream{assignments: []*proto.JobAssignment{{
			JobId:   "probe-1",
			Type:    proto.JobType_JOB_TYPE_PROBE_DESTINATION,
			Payload: []byte(`{"type":"local","repo_url":"/srv/backups","env":{}}`),
		}}}},
		probes: make(chan *proto.DestinationProbeReport, 1),
	}
	exec := executor.New(nil, nil, nil, zap.NewNop(), "", "")
	// No wrapper: the agent cannot run rclone, and says so.
	m := &Manager{exec: exec, logger: zap.NewNop(), client: client, agentID: "agent-1", sessionCtx: context.Background()}

	_ = m.jobStreamLoop(context.Background(), client, "agent-1")

	select {
	case r := <-client.probes:
		if r.CorrelationId != "probe-1" || r.AgentId != "agent-1" || r.Error == "" || len(r.Result) != 0 {
			t.Errorf("report = %+v, want an error for probe-1 from agent-1", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no probe report")
	}
	if len(client.statuses) != 0 {
		t.Errorf("the probe was reported as a job: %+v", client.statuses)
	}
}
