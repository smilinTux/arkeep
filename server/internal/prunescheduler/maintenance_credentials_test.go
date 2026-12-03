package prunescheduler

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// TestPrunePayload_MaintenanceCredentials checks which credentials a prune
// receives (ADR 0030): a prune deletes data, so it gets the maintenance
// credentials when the destination has them, otherwise the destination's own.
// It also runs on the maintenance agent.
func TestPrunePayload_MaintenanceCredentials(t *testing.T) {
	const (
		backup      = `{"access_key":"BACKUPKEY","secret_key":"backup-secret"}`
		maintenance = `{"access_key":"MAINTENANCEKEY","secret_key":"maintenance-secret"}`
	)
	tests := []struct {
		name        string
		maintenance string
		wantKey     string
		wantSecret  string
		wantCreds   string
	}{
		{"without maintenance credentials", "", "BACKUPKEY", "backup-secret", backup},
		{"with maintenance credentials", maintenance, "MAINTENANCEKEY", "maintenance-secret", maintenance},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e := newTestEnv(t)
			agent, stream := e.createAgent(t, true)
			dest := e.createDestination(t, agent.ID, func(d *db.Destination) {
				d.Type = "s3"
				d.Config = `{"bucket":"b","endpoint":"s3.example.com"}`
				d.Credentials = backup
				d.MaintenanceCredentials = db.EncryptedString(tt.maintenance)
			})

			job, err := e.newScheduler(t).TriggerNow(ctx, dest.ID)
			if err != nil {
				t.Fatalf("TriggerNow: %v", err)
			}
			if job.AgentID != agent.ID {
				t.Errorf("prune ran on agent %s, want the maintenance agent %s", job.AgentID, agent.ID)
			}
			if len(stream.sent) != 1 {
				t.Fatalf("assignments sent = %d, want 1", len(stream.sent))
			}
			var p prunePayload
			if err := json.Unmarshal(stream.sent[0].Payload, &p); err != nil {
				t.Fatalf("unmarshal payload: %v", err)
			}
			env := p.Destination.Env
			if env["AWS_ACCESS_KEY_ID"] != tt.wantKey || env["AWS_SECRET_ACCESS_KEY"] != tt.wantSecret {
				t.Errorf("env = %v, want key %s", env, tt.wantKey)
			}
			if p.Destination.Credentials != tt.wantCreds {
				t.Errorf("credentials = %q, want %q", p.Destination.Credentials, tt.wantCreds)
			}
		})
	}
}
