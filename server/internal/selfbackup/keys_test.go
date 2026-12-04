package selfbackup

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

func TestKeyring_EnsureRotateLoad(t *testing.T) {
	ctx := context.Background()
	repo := newSettingsRepo(t)
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	if k, err := LoadKeyring(ctx, repo); err != nil || len(k) != 0 || k.Current() != nil {
		t.Fatalf("empty keyring = %v, %v", k, err)
	}
	k1, err := EnsureKey(ctx, repo, t0)
	if err != nil || len(k1) != 1 {
		t.Fatalf("EnsureKey = %d keys, %v", len(k1), err)
	}
	// Ensuring again keeps the key.
	again, err := EnsureKey(ctx, repo, t0.Add(time.Hour))
	if err != nil || len(again) != 1 || again.Current().String() != k1.Current().String() {
		t.Fatalf("second EnsureKey changed the key: %d keys, %v", len(again), err)
	}
	k2, err := RotateKey(ctx, repo, t0.Add(2*time.Hour))
	if err != nil || len(k2) != 2 {
		t.Fatalf("RotateKey = %d keys, %v", len(k2), err)
	}
	if k2[0].Identity.String() != k1.Current().String() || k2.Current().String() == k1.Current().String() {
		t.Error("rotation must keep the old key and add a new current one")
	}

	loaded, err := LoadKeyring(ctx, repo)
	if err != nil || len(loaded) != 2 {
		t.Fatalf("LoadKeyring = %d keys, %v", len(loaded), err)
	}
	for i := range loaded {
		if loaded[i].Identity.String() != k2[i].Identity.String() || !loaded[i].CreatedAt.Equal(k2[i].CreatedAt) {
			t.Errorf("key %d did not round trip", i)
		}
	}
	file := loaded.IdentityFile()
	if strings.Count(file, "AGE-SECRET-KEY-") != 2 || !strings.Contains(file, "# public key: "+k2.Current().Recipient().String()) {
		t.Errorf("identity file:\n%s", strings.ReplaceAll(file, "AGE-SECRET-KEY-", "<secret>"))
	}
}

// The keyring is an encrypted setting: what the database holds is not the
// identity file.
func TestKeyring_StoredEncrypted(t *testing.T) {
	ctx := context.Background()
	_ = newSettingsRepo(t) // initialises the encryption key
	gdb := dbtest.New(t)
	repo := repositories.NewSettingsRepository(gdb)
	if _, err := EnsureKey(ctx, repo, time.Now()); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := gdb.Raw("SELECT value FROM settings WHERE key = ?", KeyIdentities).Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	if raw == "" || strings.Contains(raw, "AGE-SECRET-KEY") || strings.Contains(raw, "public key") {
		t.Error("the archive keys are stored in clear")
	}
}

// The agent's last message on success is a note, not an error: it must not
// show as the last error.
func TestRecordOutcome_SuccessHasNoError(t *testing.T) {
	ctx := context.Background()
	_ = newSettingsRepo(t)
	gdb := dbtest.New(t)
	gdb.Exec("PRAGMA foreign_keys = OFF")
	settings := repositories.NewSettingsRepository(gdb)
	jobs := repositories.NewJobRepository(gdb)
	svc, err := New(settings, nil, jobs, nil, nil, Source{}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	job := &db.Job{AgentID: uuid.New(), Type: JobType, Status: "running"}
	if err := jobs.Create(ctx, job); err != nil {
		t.Fatal(err)
	}
	svc.RecordOutcome(ctx, job.ID, "failed", "agent offline", time.Now())
	if _, out, _ := LoadSettings(ctx, settings); out.LastError != "agent offline" {
		t.Fatalf("failure not recorded: %+v", out)
	}
	svc.RecordOutcome(ctx, job.ID, "succeeded", "server backup stored as snapshot abc123", time.Now())
	_, out, err := LoadSettings(ctx, settings)
	if err != nil || out.LastStatus != "succeeded" || out.LastError != "" {
		t.Fatalf("after success: %+v, %v", out, err)
	}
}
