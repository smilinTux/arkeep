package selfbackup

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

type fakeAgents struct{ connected map[string]bool }

func (f fakeAgents) IsConnected(id string) bool                { return f.connected[id] }
func (fakeAgents) Dispatch(string, *proto.JobAssignment) error { return nil }
func (f *fakeLister) ListSnapshotTags(_ context.Context, _ uuid.UUID, _ *db.Destination, _ string) ([][]string, error) {
	f.calls++
	return f.tags, f.err
}

type fakeLister struct {
	tags  [][]string
	err   error
	calls int
}

type retireEnv struct {
	svc      *Service
	settings repositories.SettingsRepository
	jobs     repositories.JobRepository
	dest     *db.Destination
	lister   *fakeLister
	agents   fakeAgents
	old, cur string
}

// newRetireEnv sets up two archive keys, the older one used for a
// destination whose maintenance agent is connected.
func newRetireEnv(t *testing.T) *retireEnv {
	t.Helper()
	ctx := context.Background()
	_ = newSettingsRepo(t)
	gdb := dbtest.New(t)
	gdb.Exec("PRAGMA foreign_keys = OFF")
	e := &retireEnv{
		settings: repositories.NewSettingsRepository(gdb),
		jobs:     repositories.NewJobRepository(gdb),
		lister:   &fakeLister{},
		agents:   fakeAgents{connected: map[string]bool{}},
	}
	dests := repositories.NewDestinationRepository(gdb)
	agentID := uuid.New()
	e.agents.connected[agentID.String()] = true
	e.dest = &db.Destination{Name: "attic", Type: "local", Config: `{"path":"/r"}`, Enabled: true, RetentionAgentID: &agentID, RepoPassword: db.EncryptedString("repo-pw-for-test")}
	if err := dests.Create(ctx, e.dest); err != nil {
		t.Fatal(err)
	}
	svc, err := New(e.settings, dests, e.jobs, nil, e.agents, Source{}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	svc.SetSnapshotLister(e.lister)
	e.svc = svc
	k1, err := svc.EnsureKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e.old = k1[0].Fingerprint()
	if err := recordKeyUse(ctx, e.settings, e.old, e.dest.ID); err != nil {
		t.Fatal(err)
	}
	k2, err := svc.RotateKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e.cur = k2[1].Fingerprint()
	return e
}

func (e *retireEnv) keys(t *testing.T) Keyring {
	t.Helper()
	k, err := LoadKeyring(context.Background(), e.settings)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestRetireKey_Refusals(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		setup   func(t *testing.T, e *retireEnv) string // returns the fingerprint
		force   bool
		want    error
		message string
	}{
		{"the current key", func(_ *testing.T, e *retireEnv) string { return e.cur }, false, ErrCurrentKey, ""},
		{"an unknown key", func(*testing.T, *retireEnv) string { return "0000000000000000" }, false, ErrKeyNotFound, ""},
		{"snapshots tagged with the key", func(_ *testing.T, e *retireEnv) string {
			e.lister.tags = [][]string{{SnapshotTag, KeyTagPrefix + e.old}, {SnapshotTag, KeyTagPrefix + e.cur}}
			return e.old
		}, false, ErrKeyInUse, "restic forget --tag " + KeyTagPrefix},
		{"self-backups without a key tag", func(_ *testing.T, e *retireEnv) string {
			e.lister.tags = [][]string{{SnapshotTag}}
			return e.old
		}, false, ErrKeyInUse, "without a key tag"},
		{"the repository cannot be listed", func(_ *testing.T, e *retireEnv) string {
			e.lister.err = errors.New("repository locked")
			return e.old
		}, false, ErrKeyInUse, "repository locked"},
		{"the maintenance agent is offline", func(_ *testing.T, e *retireEnv) string {
			e.agents.connected[e.dest.RetentionAgentID.String()] = false
			return e.old
		}, false, ErrKeyInUse, "not connected"},
		{"a destination deleted from Arkeep", func(t *testing.T, e *retireEnv) string {
			if err := recordKeyUse(ctx, e.settings, e.old, uuid.New()); err != nil {
				t.Fatal(err)
			}
			return e.old
		}, false, ErrKeyInUse, "with force"},
		{"a self-backup is running", func(t *testing.T, e *retireEnv) string {
			job := &db.Job{AgentID: *e.dest.RetentionAgentID, Type: JobType, Status: "running"}
			if err := e.jobs.Create(ctx, job); err != nil {
				t.Fatal(err)
			}
			if err := e.jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: e.dest.ID, Status: "running"}); err != nil {
				t.Fatal(err)
			}
			return e.old
		}, false, ErrKeyInUse, "queued or running"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRetireEnv(t)
			fp := tt.setup(t, e)
			_, err := e.svc.RetireKey(ctx, fp, tt.force)
			if !errors.Is(err, tt.want) || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("err = %v, want %v containing %q", err, tt.want, tt.message)
			}
			if n := len(e.keys(t)); n != 2 {
				t.Errorf("%d keys after a refused retirement, want 2", n)
			}
			// A run in flight is refused before any repository is listed:
			// it could write its snapshot after the listing.
			if tt.message == "queued or running" && e.lister.calls != 0 {
				t.Errorf("the repository was listed %d times while a self-backup ran", e.lister.calls)
			}
		})
	}
}

func TestRetireKey_Retires(t *testing.T) {
	ctx := context.Background()
	e := newRetireEnv(t)
	// Only snapshots of the current key, and a user's own snapshot with the
	// tag of earlier builds, are left: the old key is no longer needed.
	e.lister.tags = [][]string{{SnapshotTag, KeyTagPrefix + e.cur}, {"arkeep-server"}, {"policy:x"}}
	k, err := e.svc.RetireKey(ctx, e.old, false)
	if err != nil {
		t.Fatalf("RetireKey: %v", err)
	}
	if len(k) != 1 || k[0].Fingerprint() != e.cur || e.lister.calls != 1 {
		t.Fatalf("after retirement: %d keys, lister called %d times", len(k), e.lister.calls)
	}
	if got := e.keys(t); len(got) != 1 || got[0].Fingerprint() != e.cur || strings.Contains(got.IdentityFile(), e.old) {
		t.Errorf("stored keyring still has the retired key")
	}
	usage, err := loadKeyUsage(ctx, e.settings)
	if err != nil || len(usage[e.old]) != 0 {
		t.Errorf("usage of the retired key kept: %v, %v", usage, err)
	}
	if _, err := e.svc.RetireKey(ctx, e.old, false); !errors.Is(err, ErrKeyNotFound) {
		t.Errorf("retiring again: %v, want ErrKeyNotFound", err)
	}
}

func TestRetireKey_ForceForDeletedDestination(t *testing.T) {
	ctx := context.Background()
	e := newRetireEnv(t)
	if err := recordKeyUse(ctx, e.settings, e.old, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RetireKey(ctx, e.old, true); err != nil {
		t.Fatalf("forced RetireKey: %v", err)
	}
	if n := len(e.keys(t)); n != 1 {
		t.Errorf("%d keys, want 1", n)
	}
}

func TestRotateKey_Cap(t *testing.T) {
	ctx := context.Background()
	repo := newSettingsRepo(t)
	for i := 0; i < MaxKeys; i++ {
		if _, err := RotateKey(ctx, repo, time.Now()); err != nil {
			t.Fatalf("rotation %d: %v", i+1, err)
		}
	}
	if _, err := RotateKey(ctx, repo, time.Now()); !errors.Is(err, ErrTooManyKeys) {
		t.Fatalf("rotation past the cap: %v, want ErrTooManyKeys", err)
	}
	if k, _ := LoadKeyring(ctx, repo); len(k) != MaxKeys {
		t.Errorf("%d keys, want %d", len(k), MaxKeys)
	}
}

func TestFingerprint(t *testing.T) {
	ctx := context.Background()
	repo := newSettingsRepo(t)
	k, err := RotateKey(ctx, repo, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fp := k[0].Fingerprint()
	if len(fp) != 16 || strings.Trim(fp, "0123456789abcdef") != "" {
		t.Errorf("fingerprint %q is not 16 hexadecimal digits", fp)
	}
	if !strings.Contains(k.IdentityFile(), "# fingerprint: "+fp) {
		t.Error("the identity file does not name the fingerprint")
	}
	if _, ok := k.Find(fp); !ok {
		t.Error("Find does not find the key")
	}
}

// TestSettingsAndOutcome_Concurrent saves settings and outcomes from many
// goroutines: each save is one row written under the lock, so the result is
// always one of the complete values written, never a mix.
func TestSettingsAndOutcome_Concurrent(t *testing.T) {
	ctx := context.Background()
	repo := newSettingsRepo(t)
	dest := uuid.New()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			s := Settings{Enabled: true, DestinationID: &dest, Schedule: "0 3 * * *", KeepLast: i + 1, StreamTimeoutMinutes: 60 + i}
			if _, err := SaveSettings(ctx, repo, s, time.Now()); err != nil {
				t.Error(err)
			}
		}(i)
		go func(i int) {
			defer wg.Done()
			status, msg := "succeeded", ""
			if i%2 == 1 {
				status, msg = "failed", "run failed"
			}
			if err := saveOutcome(ctx, repo, uuid.New(), status, msg, time.Now()); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	cfg, out, err := LoadSettings(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StreamTimeoutMinutes != 60+cfg.KeepLast-1 {
		t.Errorf("settings mixed from two saves: keep_last %d, stream timeout %d", cfg.KeepLast, cfg.StreamTimeoutMinutes)
	}
	if (out.LastStatus == "failed") != (out.LastError != "") || out.LastSuccessAt == nil {
		t.Errorf("outcome mixed: %+v", out)
	}
}

func TestStreamTimeoutSetting(t *testing.T) {
	id := uuid.New()
	base := Settings{Enabled: true, DestinationID: &id, Schedule: "0 3 * * *", KeepLast: 7}
	for _, tt := range []struct {
		minutes int
		valid   bool
		want    time.Duration
	}{
		{0, true, 4 * time.Hour},
		{MinStreamTimeoutMinutes, true, time.Duration(MinStreamTimeoutMinutes) * time.Minute},
		{MaxStreamTimeoutMinutes, true, time.Duration(MaxStreamTimeoutMinutes) * time.Minute},
		{MinStreamTimeoutMinutes - 1, false, 0},
		{MaxStreamTimeoutMinutes + 1, false, 0},
	} {
		s := base
		s.StreamTimeoutMinutes = tt.minutes
		if err := s.Validate(); (err == nil) != tt.valid {
			t.Errorf("%d minutes: Validate = %v, want valid %v", tt.minutes, err, tt.valid)
		}
		if tt.valid && s.StreamTimeout() != tt.want {
			t.Errorf("%d minutes: StreamTimeout = %v, want %v", tt.minutes, s.StreamTimeout(), tt.want)
		}
	}
	ctx := context.Background()
	repo := newSettingsRepo(t)
	if cfg, _, err := LoadSettings(ctx, repo); err != nil || cfg.StreamTimeout() != 4*time.Hour {
		t.Errorf("default stream timeout = %v, %v", cfg.StreamTimeout(), err)
	}
}
