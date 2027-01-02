package grpc

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
	goproto "google.golang.org/protobuf/proto"

	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// What only this fork has is numbered from 100 on in agent.proto. Up to
// sk/release-8 it took upstream's next free numbers, which upstream has used
// for other things since. The agents of those releases keep working with this
// server, so that the server can be upgraded first: their capabilities are
// read by the old numbers, and they are sent the old job types.
//
// This can go once no such agent is left.

// The capabilities of agents up to sk/release-8. Number 6 is restore_test now.
const (
	oldForkRetentionOptions = 6
	oldForkServerBackup     = 7 // from sk/release-5 on, always set
	oldForkSnapshotPins     = 8 // from sk/release-8 on
)

// oldForkJobTypes are the job types of agents up to sk/release-8. Number 12 is
// JOB_TYPE_RESTORE_TEST now.
var oldForkJobTypes = map[proto.JobType]proto.JobType{
	proto.JobType_JOB_TYPE_PROBE_DESTINATION: 12,
	proto.JobType_JOB_TYPE_SNAPSHOT_QUERY:    13,
	proto.JobType_JOB_TYPE_SERVER_BACKUP:     14,
}

// translateOldForkAgent reports whether req comes from an agent of this fork
// up to sk/release-8, and if so rewrites its capabilities to today's fields.
// Such an agent never has restore tests, although it sends number 6.
//
// It is told by what it cannot hide: no fork_numbers, and either the version of
// a release build of this fork ("0.14.0+sk5ec1e7a") or capability 7.
func translateOldForkAgent(req *proto.RegisterRequest) bool {
	caps := req.GetCapabilities()
	if caps == nil || caps.ForkNumbers {
		return false
	}
	if !strings.Contains(req.Version, "+sk") && !hasUnknownBool(caps, oldForkServerBackup) {
		return false
	}
	now := goproto.CloneOf(caps)
	now.RetentionOptions = caps.RestoreTest // number 6, oldForkRetentionOptions
	now.ServerBackup = hasUnknownBool(caps, oldForkServerBackup)
	now.SnapshotPins = hasUnknownBool(caps, oldForkSnapshotPins)
	now.RestoreTest = false
	now.ProtoReflect().SetUnknown(nil)
	req.Capabilities = now
	return true
}

// hasUnknownBool reports whether caps carries field number, which agent.proto
// does not define, with the value true.
func hasUnknownBool(caps *proto.AgentCapabilities, number protowire.Number) bool {
	set := false
	for b := caps.ProtoReflect().GetUnknown(); len(b) > 0; {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return false
		}
		b = b[n:]
		if num == number && typ == protowire.VarintType {
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return false
			}
			set = protowire.DecodeBool(v)
		}
		if n = protowire.ConsumeFieldValue(num, typ, b); n < 0 {
			return false
		}
		b = b[n:]
	}
	return set
}

// oldForkJobStream is the job stream of an agent up to sk/release-8.
type oldForkJobStream struct {
	proto.AgentService_StreamJobsServer
}

// Send sends job with the number the agent knows its type by. It refuses a
// restore test, which the agent would take for a destination probe; the server
// does not start one on an agent without the capability in the first place.
func (s oldForkJobStream) Send(job *proto.JobAssignment) error {
	if job.Type == proto.JobType_JOB_TYPE_RESTORE_TEST {
		return fmt.Errorf("the agent is too old for job type %s", job.Type)
	}
	if old, ok := oldForkJobTypes[job.Type]; ok {
		job = goproto.CloneOf(job)
		job.Type = old
	}
	return s.AgentService_StreamJobsServer.Send(job)
}

// setOldForkAgent remembers whether an agent registered with the old numbers.
func (s *Server) setOldForkAgent(agentID string, old bool) {
	s.capabilitiesMu.Lock()
	defer s.capabilitiesMu.Unlock()
	if old {
		s.oldForkAgents[agentID] = true
	} else {
		delete(s.oldForkAgents, agentID)
	}
}

// jobStream returns the stream to send jobs to an agent on. Every agent
// registers before it opens its stream, also after a restart of the server.
func (s *Server) jobStream(agentID string, stream proto.AgentService_StreamJobsServer) proto.AgentService_StreamJobsServer {
	s.capabilitiesMu.Lock()
	defer s.capabilitiesMu.Unlock()
	if s.oldForkAgents[agentID] {
		return oldForkJobStream{stream}
	}
	return stream
}
