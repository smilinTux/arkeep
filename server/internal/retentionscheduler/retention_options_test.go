package retentionscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/shared/retention"
)

var updateOptionsContract = flag.Bool("update-options-contract", false, "rewrite the retention options payload golden file")

// sweepWithOptions triggers a sweep of a destination with one attached
// policy, retention settings set by mutate, on an agent with or without the
// retention options capability, and returns the dispatched payload (nil when
// nothing was sent) and TriggerNow's error.
func sweepWithOptions(t *testing.T, capable bool, mutate func(*db.Destination)) (map[string]any, error) {
	t.Helper()
	ctx := context.Background()
	e := newTestEnv(t)
	agent := e.createAgent(t, "retention-agent")
	agent.RetentionOptionsAvailable = capable
	if err := e.agents.Update(ctx, agent); err != nil {
		t.Fatalf("update agent: %v", err)
	}
	stream := &recordingStream{}
	e.agentMgr.Register(agent.ID.String(), "host", false, stream)
	dest := e.createDestination(t, "d", func(d *db.Destination) {
		d.RetentionEnabled = true
		d.RetentionAgentID = &agent.ID
		d.RetentionDaily = 7
		mutate(d)
	})
	policy := &db.Policy{Name: "p", AgentID: agent.ID, Schedule: "@daily", Sources: `[{"type":"directory","path":"/data"}]`, RepoPassword: "policy-pass"}
	if err := e.policies.Create(ctx, policy); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	if err := e.policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: policy.ID, DestinationID: dest.ID}); err != nil {
		t.Fatalf("attach policy: %v", err)
	}
	_, err := e.newScheduler(t).TriggerNow(ctx, dest.ID)
	if len(stream.sent) == 0 {
		return nil, err
	}
	var payload map[string]any
	if jsonErr := json.Unmarshal(stream.sent[0].Payload, &payload); jsonErr != nil {
		t.Fatalf("unmarshal payload: %v", jsonErr)
	}
	return payload, err
}

// TestSweep_DefaultPayloadUnchanged: a destination without the new options
// sends exactly the fields it sent before they existed, so an agent of any
// version runs the same forget --prune, and needs no capability.
func TestSweep_DefaultPayloadUnchanged(t *testing.T) {
	payload, err := sweepWithOptions(t, false, func(*db.Destination) {})
	if err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	if _, ok := payload["prune"]; ok {
		t.Errorf("payload has a prune field: %v", payload["prune"])
	}
	keys := []string{}
	for k := range payload["retention"].(map[string]any) {
		keys = append(keys, k)
	}
	if len(keys) != 6 {
		t.Errorf("retention fields = %v, want only last, hourly, daily, weekly, monthly, yearly", keys)
	}
}

func TestSweep_OptionsInPayload(t *testing.T) {
	payload, err := sweepWithOptions(t, true, func(d *db.Destination) {
		d.RetentionWithin = "2d"
		d.RetentionWithinDaily = "30d"
		d.RetentionKeepTags = `["keep"]`
		d.PruneSchedule = "0 4 * * 0"
		d.PruneMaxUnused = "10%"
	})
	if err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	r := payload["retention"].(map[string]any)
	if r["within"] != "2d" || r["within_daily"] != "30d" || !reflect.DeepEqual(r["keep_tags"], []any{"keep"}) || r["daily"] != float64(7) {
		t.Errorf("retention = %v, want the counts plus within 2d, within_daily 30d, keep_tags [keep]", r)
	}
	if p := payload["prune"]; !reflect.DeepEqual(p, map[string]any{"separate": true, "max_unused": "10%"}) {
		t.Errorf("prune = %v, want separate with max_unused 10%%", p)
	}
}

// TestSweep_OptionsRefusedOnOldAgent: an agent without the capability would
// ignore the options and forget more than the destination keeps, so the
// sweep is refused and nothing is sent.
func TestSweep_OptionsRefusedOnOldAgent(t *testing.T) {
	for name, mutate := range map[string]func(*db.Destination){
		"keep within":    func(d *db.Destination) { d.RetentionWithinWeekly = "3m" },
		"keep tag":       func(d *db.Destination) { d.RetentionKeepTags = `["keep"]` },
		"prune schedule": func(d *db.Destination) { d.PruneSchedule = "0 4 * * 0" },
		"max unused":     func(d *db.Destination) { d.PruneMaxUnused = "unlimited" },
	} {
		t.Run(name, func(t *testing.T) {
			payload, err := sweepWithOptions(t, false, mutate)
			if !errors.Is(err, ErrRetentionOptionsUnsupported) {
				t.Errorf("TriggerNow error = %v, want ErrRetentionOptionsUnsupported", err)
			}
			if payload != nil {
				t.Errorf("a sweep was sent: %v", payload)
			}
		})
	}
}

// TestSweep_CorruptKeepTagsNotSent: a keep tags column that cannot be read
// refuses the sweep, on any agent, rather than forgetting what they protect.
func TestSweep_CorruptKeepTagsNotSent(t *testing.T) {
	for _, capable := range []bool{true, false} {
		payload, err := sweepWithOptions(t, capable, func(d *db.Destination) { d.RetentionKeepTags = `{` })
		if err == nil || !strings.Contains(err.Error(), "keep tags") || payload != nil {
			t.Errorf("capable %v: TriggerNow = %v, payload %v; want an error naming the keep tags and nothing sent", capable, err, payload)
		}
	}
}

// TestRetentionOptionsPayloadContract pins the JSON the server sends for a
// sweep with every option (shared/testdata/contract/retention_options.json).
// The agent test decodes the same file, so a field rename on either side
// fails a test.
func TestRetentionOptionsPayloadContract(t *testing.T) {
	const path = "../../../shared/testdata/contract/retention_options.json"
	payload := retentionSweepPayload{
		Destination: destinationPayload{
			DestinationID: "dest-1",
			Type:          "s3",
			RepoURL:       "s3:https://s3.example.com/bucket/repo",
			Credentials:   `{"access_key_id":"key"}`,
			Config:        `{"endpoint":"s3.example.com"}`,
			Env:           map[string]string{"AWS_ACCESS_KEY_ID": "key"},
		},
		RepoPassword: "repo-secret",
		Retention: retentionPayload{
			Last: 1, Hourly: 2, Daily: 7, Weekly: 4, Monthly: 6, Yearly: 1,
			Options: retention.Options{
				Within: "2d", WithinHourly: "48h", WithinDaily: "30d", WithinWeekly: "3m",
				WithinMonthly: "1y", WithinYearly: "10y", KeepTags: []string{"keep"},
			},
		},
		Tags:  []string{"policy:019f8ab0-ff71-7dc8-a8a9-4ec2237387e8"},
		Prune: &retention.Prune{Separate: true, MaxUnused: "10%"},
	}
	got, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if *updateOptionsContract {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update-options-contract): %v", err)
	}
	var gotV, wantV any
	if err := json.Unmarshal(got, &gotV); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &wantV); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotV, wantV) {
		t.Errorf("payload differs from retention_options.json (run with -update-options-contract if intended)\ngot:  %s\nwant: %s", got, want)
	}
}
