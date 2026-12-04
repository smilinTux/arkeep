package selfbackup

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

func newSettingsRepo(t *testing.T) repositories.SettingsRepository {
	t.Helper()
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatal(err)
	}
	return repositories.NewSettingsRepository(dbtest.New(t))
}

func TestSettingsValidate(t *testing.T) {
	id := uuid.New()
	tests := []struct {
		name    string
		s       Settings
		wantErr bool
	}{
		{"enabled and complete", Settings{Enabled: true, DestinationID: &id, Schedule: "0 3 * * *", KeepLast: 7}, false},
		{"disabled and empty", Settings{KeepLast: 7}, false},
		{"enabled without destination", Settings{Enabled: true, Schedule: "0 3 * * *", KeepLast: 7}, true},
		{"enabled without schedule", Settings{Enabled: true, DestinationID: &id, KeepLast: 7}, true},
		{"invalid schedule", Settings{DestinationID: &id, Schedule: "every day", KeepLast: 7}, true},
		{"keep_last zero", Settings{Enabled: true, DestinationID: &id, Schedule: "0 3 * * *", KeepLast: 0}, true},
		{"keep_last too high", Settings{Enabled: true, DestinationID: &id, Schedule: "0 3 * * *", KeepLast: MaxKeepLast + 1}, true},
		{"descriptor schedule", Settings{Enabled: true, DestinationID: &id, Schedule: "@daily", KeepLast: 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.s.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrInvalidSettings) {
				t.Errorf("error %v does not wrap ErrInvalidSettings", err)
			}
		})
	}
}

func TestLoadSettings_Defaults(t *testing.T) {
	s, o, err := LoadSettings(context.Background(), newSettingsRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	if s.Enabled || s.DestinationID != nil || s.Schedule != DefaultSchedule || s.KeepLast != DefaultKeepLast {
		t.Errorf("defaults = %+v", s)
	}
	if o.LastRunAt != nil || o.LastSuccessAt != nil || o.LastStatus != "" {
		t.Errorf("outcome = %+v", o)
	}
}

// TestSaveSettings_ConfiguredAt checks that ConfiguredAt moves only when what
// decides the next run changes, so tuning keep_last does not reset the
// overdue clock.
func TestSaveSettings_ConfiguredAt(t *testing.T) {
	ctx := context.Background()
	repo := newSettingsRepo(t)
	id := uuid.New()
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	s, err := SaveSettings(ctx, repo, Settings{Enabled: true, DestinationID: &id, Schedule: "0 3 * * *", KeepLast: 7}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if s.ConfiguredAt == nil || !s.ConfiguredAt.Equal(t0) {
		t.Fatalf("ConfiguredAt = %v, want %v", s.ConfiguredAt, t0)
	}

	s, _ = SaveSettings(ctx, repo, Settings{Enabled: true, DestinationID: &id, Schedule: "0 3 * * *", KeepLast: 9}, t0.Add(time.Hour))
	if !s.ConfiguredAt.Equal(t0) {
		t.Errorf("keep_last change moved ConfiguredAt to %v", s.ConfiguredAt)
	}

	t2 := t0.Add(2 * time.Hour)
	s, _ = SaveSettings(ctx, repo, Settings{Enabled: true, DestinationID: &id, Schedule: "0 4 * * *", KeepLast: 9}, t2)
	if !s.ConfiguredAt.Equal(t2) {
		t.Errorf("schedule change: ConfiguredAt = %v, want %v", s.ConfiguredAt, t2)
	}

	got, _, err := LoadSettings(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.DestinationID == nil || *got.DestinationID != id || got.Schedule != "0 4 * * *" || got.KeepLast != 9 || !got.ConfiguredAt.Equal(t2) {
		t.Errorf("loaded = %+v", got)
	}
}

func TestSaveOutcome(t *testing.T) {
	ctx := context.Background()
	repo := newSettingsRepo(t)
	job := uuid.New()
	t1 := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	if err := saveOutcome(ctx, repo, job, "succeeded", "", t1); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(24 * time.Hour)
	if err := saveOutcome(ctx, repo, job, "failed", "agent offline", t2); err != nil {
		t.Fatal(err)
	}
	_, o, err := LoadSettings(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if o.LastStatus != "failed" || o.LastError != "agent offline" || !o.LastRunAt.Equal(t2) || !o.LastSuccessAt.Equal(t1) || o.LastJobID != job.String() {
		t.Errorf("outcome = %+v", o)
	}
}

func TestOverdue(t *testing.T) {
	daily := "0 3 * * *"
	at := func(s string) *time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	tests := []struct {
		name string
		cfg  Settings
		out  Outcome
		now  string
		want bool
	}{
		{"never configured", Settings{Schedule: daily}, Outcome{}, "2026-01-10T00:00:00Z", false},
		{"configured, first run not due yet", Settings{Schedule: daily, ConfiguredAt: at("2026-01-01T10:00:00Z")}, Outcome{}, "2026-01-02T03:30:00Z", false},
		{"configured, first run missed", Settings{Schedule: daily, ConfiguredAt: at("2026-01-01T10:00:00Z")}, Outcome{}, "2026-01-02T04:01:00Z", true},
		{"recent success", Settings{Schedule: daily, ConfiguredAt: at("2026-01-01T10:00:00Z")}, Outcome{LastSuccessAt: at("2026-01-05T03:01:00Z")}, "2026-01-06T03:59:00Z", false},
		{"success too old", Settings{Schedule: daily, ConfiguredAt: at("2026-01-01T10:00:00Z")}, Outcome{LastSuccessAt: at("2026-01-05T03:01:00Z")}, "2026-01-06T04:01:00Z", true},
		{"reconfigured after the last success", Settings{Schedule: daily, ConfiguredAt: at("2026-01-08T10:00:00Z")}, Outcome{LastSuccessAt: at("2026-01-05T03:01:00Z")}, "2026-01-09T03:30:00Z", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := overdue(tt.cfg, tt.out, *at(tt.now), time.UTC); got != tt.want {
				t.Errorf("overdue = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestNextRunInLocalZone reads the schedule in the given zone, as the
// scheduler runs it in the server's: 02:30 in UTC+2 is 00:30 UTC.
func TestNextRunInLocalZone(t *testing.T) {
	zone := time.FixedZone("plus2", 2*60*60)
	from := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	got := Settings{Schedule: "30 2 * * *"}.nextRunIn(from, zone)
	if want := time.Date(2026, 1, 2, 0, 30, 0, 0, time.UTC); got == nil || !got.Equal(want) {
		t.Errorf("next run = %v, want %v", got, want)
	}
}
