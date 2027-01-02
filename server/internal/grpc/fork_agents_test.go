package grpc

import (
	"context"
	"testing"

	"go.uber.org/zap"
	"google.golang.org/protobuf/encoding/protowire"
	goproto "google.golang.org/protobuf/proto"

	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// wireCapabilities decodes the capabilities an agent sends as the numbers set.
func wireCapabilities(t *testing.T, numbers ...protowire.Number) *proto.AgentCapabilities {
	t.Helper()
	var b []byte
	for _, n := range numbers {
		b = protowire.AppendTag(b, n, protowire.VarintType)
		b = protowire.AppendVarint(b, 1)
	}
	caps := &proto.AgentCapabilities{}
	if err := goproto.Unmarshal(b, caps); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	return caps
}

// recordingStream keeps the job types sent on it.
type recordingStream struct {
	proto.AgentService_StreamJobsServer
	sent []proto.JobType
}

func (s *recordingStream) Send(job *proto.JobAssignment) error {
	s.sent = append(s.sent, job.Type)
	return nil
}

// TestRegister_ForkAgents registers agents of every kind by the numbers they
// send, and checks what the server believes of them and the job types it sends
// them. An agent of sk/release-7 sends 1 and 4 to 7: it must not pass for one
// with restore tests, upstream's number 6.
func TestRegister_ForkAgents(t *testing.T) {
	type want struct{ restoreTest, retentionOptions, serverBackup, snapshotPins bool }
	probe, query, backup, test := proto.JobType_JOB_TYPE_PROBE_DESTINATION, proto.JobType_JOB_TYPE_SNAPSHOT_QUERY,
		proto.JobType_JOB_TYPE_SERVER_BACKUP, proto.JobType_JOB_TYPE_RESTORE_TEST
	now := []proto.JobType{proto.JobType_JOB_TYPE_BACKUP, probe, query, backup, test}
	old := []proto.JobType{proto.JobType_JOB_TYPE_BACKUP, 12, 13, 14}
	for _, tt := range []struct {
		name    string
		version string
		numbers []protowire.Number
		want    want
		jobs    []proto.JobType
	}{
		{"sk/release-4", "0.13.2+sk64bccd4", []protowire.Number{4, 5, 6}, want{retentionOptions: true}, old},
		{"sk/release-7", "0.14.0+sk5ec1e7a", []protowire.Number{1, 4, 5, 6, 7}, want{retentionOptions: true, serverBackup: true}, old},
		{"sk/release-7, built without a version", "dev", []protowire.Number{1, 4, 5, 6, 7}, want{retentionOptions: true, serverBackup: true}, old},
		{"sk/release-8", "0.14.1+sk9333258", []protowire.Number{1, 4, 5, 6, 7, 8}, want{retentionOptions: true, serverBackup: true, snapshotPins: true}, old},
		{"this release", "0.14.1+sk1234567", []protowire.Number{1, 4, 5, 6, 100, 101, 102, 103}, want{true, true, true, true}, now},
		{"upstream with restore tests", "0.15.0", []protowire.Number{1, 4, 5, 6}, want{restoreTest: true}, now},
		{"upstream v0.14.1", "0.14.1", []protowire.Number{1, 4, 5}, want{}, now},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			agents := repositories.NewAgentRepository(dbtest.New(t))
			s := New(Config{}, nil, agents, nil, nil, nil, nil, nil, zap.NewNop())

			// The second registration takes the other path, and replaces
			// whatever an upgrade of the agent has changed.
			id := ""
			for range 2 {
				resp, err := s.Register(ctx, &proto.RegisterRequest{Hostname: "web-01", AgentId: id, Version: tt.version, Capabilities: wireCapabilities(t, tt.numbers...)})
				if err != nil {
					t.Fatalf("Register: %v", err)
				}
				id = resp.AgentId
				all, _, err := agents.List(ctx, repositories.ListOptions{Limit: 10})
				if err != nil || len(all) != 1 {
					t.Fatalf("List: %d agents, %v", len(all), err)
				}
				a := all[0]
				if got := (want{a.RestoreTestAvailable, a.RetentionOptionsAvailable, a.ServerBackupAvailable, a.SnapshotPinsAvailable}); got != tt.want {
					t.Errorf("capabilities = %+v, want %+v", got, tt.want)
				}
				if !a.RepairAvailable || !a.RepositoryRetentionAvailable {
					t.Errorf("repair %t, repository retention %t, want both", a.RepairAvailable, a.RepositoryRetentionAvailable)
				}
			}

			rec := &recordingStream{}
			stream := s.jobStream(id, rec)
			for _, jobType := range now {
				job := &proto.JobAssignment{JobId: "j", Type: jobType}
				err := stream.Send(job)
				if refused := jobType == test && len(tt.jobs) == len(old); (err != nil) != refused {
					t.Errorf("send %s: %v, want refused %t", jobType, err, refused)
				}
				if job.Type != jobType {
					t.Errorf("sending changed the caller's job to %s", job.Type)
				}
			}
			if len(rec.sent) != len(tt.jobs) {
				t.Fatalf("sent %v, want %v", rec.sent, tt.jobs)
			}
			for i := range rec.sent {
				if rec.sent[i] != tt.jobs[i] {
					t.Errorf("sent %v, want %v", rec.sent, tt.jobs)
					break
				}
			}
		})
	}
}

// TestRegister_ForkAgentUpgraded checks that an agent upgraded to this release
// is sent today's job types again.
func TestRegister_ForkAgentUpgraded(t *testing.T) {
	ctx := context.Background()
	s := New(Config{}, nil, repositories.NewAgentRepository(dbtest.New(t)), nil, nil, nil, nil, nil, zap.NewNop())
	resp, err := s.Register(ctx, &proto.RegisterRequest{Hostname: "web-01", Capabilities: wireCapabilities(t, 6, 7)})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, old := s.jobStream(resp.AgentId, &recordingStream{}).(oldForkJobStream); !old {
		t.Error("an old agent got the stream of a new one")
	}
	if _, err := s.Register(ctx, &proto.RegisterRequest{Hostname: "web-01", AgentId: resp.AgentId, Capabilities: wireCapabilities(t, 6, 100, 101)}); err != nil {
		t.Fatalf("Register again: %v", err)
	}
	if _, old := s.jobStream(resp.AgentId, &recordingStream{}).(oldForkJobStream); old {
		t.Error("an upgraded agent is still sent the old job types")
	}
}
