package connection

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap"
)

func TestAnswerSnapshotQuery(t *testing.T) {
	m := &Manager{logger: zap.NewNop()}
	for _, tc := range []struct {
		name, payload, wantErr string
	}{
		{"not json", `{`, "failed to parse snapshot query"},
		{"unknown op", `{"op":"teleport"}`, `does not support the snapshot query "teleport"`},
		{"preview without restic", `{"op":"restore_preview","restore_preview":{}}`, "restic is unavailable"},
		{"versions without a path", `{"op":"file_versions","file_versions":{"restic_snapshot_ids":["a"]}}`, "needs snapshot IDs and a path"},
		{"versions without snapshots", `{"op":"file_versions","file_versions":{"path":"/a"}}`, "needs snapshot IDs and a path"},
		{"versions without restic", `{"op":"file_versions","file_versions":{"restic_snapshot_ids":["a"],"path":"/a"}}`, "restic is unavailable"},
		{"diff without a base", `{"op":"diff","diff":{"target":"b"}}`, "needs a base and a target"},
		{"diff without restic", `{"op":"diff","diff":{"base":"a","target":"b"}}`, "restic is unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := m.answerSnapshotQuery(context.Background(), []byte(tc.payload))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("answerSnapshotQuery() error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestSnapshotQueryPayloadContract(t *testing.T) {
	var p snapshotQueryPayload
	strictContractDecode(t, "query-restore-preview.json", &p)
	if p.Op != "restore_preview" || len(p.RestorePreview) == 0 {
		t.Errorf("query not decoded: %+v", p)
	}
}

// strictQueryDecode decodes the input of the server's query in the golden
// file name, the field op of its JSON, into v and fails on any field the
// agent does not know.
func strictQueryDecode(t *testing.T, name, op string, v any) {
	t.Helper()
	raw, err := os.ReadFile("../../../shared/testdata/contract/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var outer map[string]any
	if err := json.Unmarshal(raw, &outer); err != nil {
		t.Fatal(err)
	}
	if outer["op"] != op {
		t.Fatalf("%s: op = %v, want %s", name, outer["op"], op)
	}
	input, _ := outer[op].(map[string]any)
	// The agent does not use the destination's ID.
	if dest, ok := input["destination"].(map[string]any); ok {
		delete(dest, "destination_id")
	}
	inner, _ := json.Marshal(input)
	dec := json.NewDecoder(bytes.NewReader(inner))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("agent cannot decode the server %s query: %v", op, err)
	}
}

// TestFileVersionsQueryContract decodes the server's file_versions query
// strictly: a field renamed on either side fails here.
func TestFileVersionsQueryContract(t *testing.T) {
	var q fileVersionsQuery
	strictQueryDecode(t, "query-file-versions.json", "file_versions", &q)
	if q.Path == "" || len(q.ResticSnapshotIDs) != 2 || q.RepoPassword == "" || q.Destination.RepoURL == "" {
		t.Errorf("query not decoded: %+v", q)
	}
}

func TestDiffQueryContract(t *testing.T) {
	var q snapshotDiffQuery
	strictQueryDecode(t, "query-diff.json", "diff", &q)
	if q.Base == "" || q.Target == "" || q.RepoPassword == "" || q.Destination.RepoURL == "" {
		t.Errorf("query not decoded: %+v", q)
	}
}
