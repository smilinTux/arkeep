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

// TestFileVersionsQueryContract decodes the server's file_versions query
// strictly: a field renamed on either side fails here.
func TestFileVersionsQueryContract(t *testing.T) {
	raw, err := os.ReadFile("../../../shared/testdata/contract/query-file-versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var outer struct {
		Op           string         `json:"op"`
		FileVersions map[string]any `json:"file_versions"`
	}
	if err := json.Unmarshal(raw, &outer); err != nil {
		t.Fatal(err)
	}
	// The agent does not use the destination's ID.
	if dest, ok := outer.FileVersions["destination"].(map[string]any); ok {
		delete(dest, "destination_id")
	}
	inner, _ := json.Marshal(outer.FileVersions)
	dec := json.NewDecoder(bytes.NewReader(inner))
	dec.DisallowUnknownFields()
	var q fileVersionsQuery
	if err := dec.Decode(&q); err != nil {
		t.Fatalf("agent cannot decode the server file_versions query: %v", err)
	}
	if outer.Op != "file_versions" || q.Path == "" || len(q.ResticSnapshotIDs) != 2 || q.RepoPassword == "" || q.Destination.RepoURL == "" {
		t.Errorf("query not decoded: %+v", q)
	}
}
