package executor

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// TestRestorePayloadContract decodes the golden restore payload the server
// test pins (shared/testdata/contract/restore.json). DisallowUnknownFields
// makes a field the server adds and the agent ignores fail here.
func TestRestorePayloadContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/restore.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p restorePayload
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("agent cannot decode the server restore payload: %v", err)
	}
	if p.ResticSnapshotID == "" || p.RepoPassword == "" || p.TargetPath == "" {
		t.Errorf("snapshot id, repo password or target path not decoded: %+v", p)
	}
	if len(p.IncludePaths) == 0 {
		t.Error("include_paths not decoded")
	}
	if p.Overwrite == "" || !p.Delete || !p.Verify {
		t.Errorf("restore options not decoded: %+v", p.RestoreOptions)
	}
	d := p.Destination
	if d.Type == "" || d.RepoURL == "" || len(d.Env) == 0 {
		t.Errorf("destination type, repo_url or env not decoded: %+v", d)
	}
}

// TestRepairPayloadContract decodes the golden repair payload the server test
// pins (shared/testdata/contract/repair.json), refusing fields the agent
// would ignore.
func TestRepairPayloadContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/repair.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p repairPayload
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("agent cannot decode the server repair payload: %v", err)
	}
	if p.RepoPassword == "" || p.Destination.RepoURL == "" || len(p.Destination.Env) == 0 {
		t.Errorf("password, repo_url or env not decoded: %+v", p)
	}
	r := p.Repair
	if r.Action == "" || !r.Apply || !r.Forget || len(r.Hosts) == 0 || len(r.Tags) == 0 || len(r.SnapshotIDs) == 0 {
		t.Errorf("repair parameters not decoded: %+v", r)
	}
	if err := r.Validate(); err != nil {
		t.Errorf("the golden repair parameters do not validate: %v", err)
	}
}

// TestRetentionPayloadContract decodes the golden retention sweep payload the
// server test pins (shared/testdata/contract/retention.json), refusing fields
// the agent would ignore: an agent that dropped "repository" would skip the
// repository-wide pass and report success.
func TestRetentionPayloadContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/retention.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p retentionSweepPayload
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("agent cannot decode the server retention payload: %v", err)
	}
	if p.RepoPassword == "" || p.Destination.RepoURL == "" || len(p.Tags) == 0 || p.Retention.Daily == 0 {
		t.Errorf("payload not decoded: %+v", p)
	}
	if p.Repository == nil || p.Repository.Validate() != nil || len(p.Repository.Hosts) == 0 || len(p.Repository.Tags) == 0 {
		t.Errorf("repository pass = %+v, want a valid one with filters", p.Repository)
	}
}

// TestCheckPayloadContract decodes the golden check payload the server test
// pins (shared/testdata/contract/check.json), refusing fields the agent
// would ignore.
func TestCheckPayloadContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/check.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p checkPayload
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("agent cannot decode the server check payload: %v", err)
	}
	if p.Mode != "rolling" || p.RollingPart != 3 || p.RollingParts != 30 || p.RepoPassword == "" || p.Destination.RepoURL == "" {
		t.Errorf("check payload not decoded: %+v", p)
	}
}

// TestRestorePreviewQueryContract decodes the restore in the golden restore
// preview query (shared/testdata/contract/query-restore-preview.json) as the
// executor does, refusing fields it would ignore.
func TestRestorePreviewQueryContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/query-restore-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	var q struct {
		Op             string          `json:"op"`
		RestorePreview json.RawMessage `json:"restore_preview"`
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatal(err)
	}
	if q.Op != "restore_preview" {
		t.Errorf("op = %q, want restore_preview", q.Op)
	}
	dec := json.NewDecoder(bytes.NewReader(q.RestorePreview))
	dec.DisallowUnknownFields()
	var p restorePayload
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("agent cannot decode the restore of a preview query: %v", err)
	}
	if err := p.validate(); err != nil {
		t.Errorf("the golden preview restore does not validate: %v", err)
	}
}

// TestServerBackupPayloadContract decodes the golden self-backup payload the
// server test pins (shared/testdata/contract/server_backup.json), refusing
// fields the agent would ignore.
func TestServerBackupPayloadContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/server_backup.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p serverBackupPayload
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("agent cannot decode the server self-backup payload: %v", err)
	}
	if p.RepoPassword == "" || p.Tag == "" || p.KeyTag == "" || p.Filename == "" || p.KeepLast == 0 || !p.SkipForget {
		t.Errorf("self-backup fields not decoded: %+v", p)
	}
	d := p.Destination
	if d.Type == "" || d.RepoURL == "" || len(d.Env) == 0 || !d.RepoMustExist {
		t.Errorf("destination not decoded: %+v", d)
	}
}

// TestRestoreTestPayloadContract decodes the golden restore test payload the
// server test pins (shared/testdata/contract/restore_test.json), refusing
// fields the agent would ignore.
func TestRestoreTestPayloadContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/restore_test.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p restoreTestPayload
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("agent cannot decode the server restore test payload: %v", err)
	}
	if err := restoretest.ValidateRun(p.Mode, p.MaxBytes); err != nil || p.RepoPassword == "" || p.Destination.RepoURL == "" {
		t.Errorf("restore test payload not decoded: %+v (%v)", p, err)
	}
	want := []restoreTestSnapshot{{ResticSnapshotID: "3f2a9c1e"}, {ResticSnapshotID: "5b7d4f6a", CommandSource: "app-db"}}
	if !slices.Equal(p.Snapshots, want) {
		t.Errorf("snapshots = %+v, want %+v", p.Snapshots, want)
	}
}
