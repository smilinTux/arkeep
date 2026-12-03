package connection

import (
	"context"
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
