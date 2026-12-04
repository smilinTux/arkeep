package selfbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// Setting keys. The self-backup keeps its configuration and its last outcome
// in the settings table, so the status survives job-log retention. Each is
// one JSON value: a write replaces it whole, so two writers can never leave
// fields from one beside fields from the other.
const (
	KeyConfig  = "self_backup.config"
	KeyOutcome = "self_backup.outcome"
)

// settingsMu serialises the read-modify-write of both settings (the outcome
// keeps the last success across a failure; the configuration keeps
// ConfiguredAt across a save that changes nothing that matters).
var settingsMu sync.Mutex

// Limits on KeepLast. The archive is small next to the repository, and a
// low floor keeps one bad run from leaving a single copy.
const (
	MinKeepLast     = 1
	MaxKeepLast     = 365
	DefaultKeepLast = 14
	DefaultSchedule = "30 2 * * *"

	// The archive stream is cut after StreamTimeoutMinutes: a stalled reader
	// must not hold a database copy forever.
	MinStreamTimeoutMinutes     = 10
	MaxStreamTimeoutMinutes     = 24 * 60
	DefaultStreamTimeoutMinutes = 4 * 60
)

// Settings is the self-backup configuration an admin saves.
type Settings struct {
	Enabled       bool       `json:"enabled"`
	DestinationID *uuid.UUID `json:"destination_id"`
	Schedule      string     `json:"schedule"`
	KeepLast      int        `json:"keep_last"`
	// StreamTimeoutMinutes bounds one archive stream.
	StreamTimeoutMinutes int `json:"stream_timeout_minutes"`
	// ConfiguredAt is when the destination or schedule last changed: the
	// first run is expected after it, so a fresh setup is not overdue.
	ConfiguredAt *time.Time `json:"configured_at,omitempty"`
}

// Outcome is the result of the latest self-backup job.
type Outcome struct {
	LastRunAt     *time.Time `json:"last_run_at"`
	LastStatus    string     `json:"last_status"`
	LastError     string     `json:"last_error"`
	LastJobID     string     `json:"last_job_id"`
	LastSuccessAt *time.Time `json:"last_success_at"`
}

// Failing reports whether the last run ended without a backup: failed,
// cancelled, or interrupted (its agent disconnected, or the server
// restarted, while it ran). Each leaves the server as unprotected as a
// failure does.
func (o Outcome) Failing() bool {
	switch o.LastStatus {
	case "failed", "cancelled", "interrupted":
		return true
	}
	return false
}

// ErrInvalidSettings wraps every validation error of Validate.
var ErrInvalidSettings = errors.New("invalid self-backup settings")

// cronParser accepts the five-field expressions the rest of Arkeep uses.
var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Validate checks the settings before they are saved. A disabled self-backup
// may be saved half configured.
func (s Settings) Validate() error {
	if s.KeepLast < MinKeepLast || s.KeepLast > MaxKeepLast {
		return fmt.Errorf("%w: keep_last must be between %d and %d", ErrInvalidSettings, MinKeepLast, MaxKeepLast)
	}
	if s.StreamTimeoutMinutes != 0 && (s.StreamTimeoutMinutes < MinStreamTimeoutMinutes || s.StreamTimeoutMinutes > MaxStreamTimeoutMinutes) {
		return fmt.Errorf("%w: stream_timeout_minutes must be between %d and %d", ErrInvalidSettings, MinStreamTimeoutMinutes, MaxStreamTimeoutMinutes)
	}
	if s.Schedule != "" {
		if _, err := cronParser.Parse(s.Schedule); err != nil {
			return fmt.Errorf("%w: schedule is not a valid cron expression: %v", ErrInvalidSettings, err)
		}
	}
	if !s.Enabled {
		return nil
	}
	if s.DestinationID == nil {
		return fmt.Errorf("%w: choose a destination", ErrInvalidSettings)
	}
	if s.Schedule == "" {
		return fmt.Errorf("%w: a schedule is required", ErrInvalidSettings)
	}
	return nil
}

// NextRun returns the first scheduled run after t, or nil when the schedule is
// empty or invalid. The schedule is read in the server's local time zone, as
// the scheduler (gocron's default location) runs it.
func (s Settings) NextRun(t time.Time) *time.Time {
	return s.nextRunIn(t, time.Local)
}

func (s Settings) nextRunIn(t time.Time, loc *time.Location) *time.Time {
	if s.Schedule == "" {
		return nil
	}
	sched, err := cronParser.Parse(s.Schedule)
	if err != nil {
		return nil
	}
	next := sched.Next(t.In(loc)).UTC()
	return &next
}

// StreamTimeout is the configured stream deadline, the default when unset.
func (s Settings) StreamTimeout() time.Duration {
	if s.StreamTimeoutMinutes <= 0 {
		return DefaultStreamTimeoutMinutes * time.Minute
	}
	return time.Duration(s.StreamTimeoutMinutes) * time.Minute
}

// LoadSettings reads the saved settings, with defaults for what is missing.
func LoadSettings(ctx context.Context, repo repositories.SettingsRepository) (Settings, Outcome, error) {
	s := Settings{Schedule: DefaultSchedule, KeepLast: DefaultKeepLast, StreamTimeoutMinutes: DefaultStreamTimeoutMinutes}
	var o Outcome
	if err := loadJSON(ctx, repo, KeyConfig, &s); err != nil {
		return Settings{}, Outcome{}, err
	}
	if err := loadJSON(ctx, repo, KeyOutcome, &o); err != nil {
		return Settings{}, Outcome{}, err
	}
	if s.KeepLast <= 0 {
		s.KeepLast = DefaultKeepLast
	}
	if s.StreamTimeoutMinutes <= 0 {
		s.StreamTimeoutMinutes = DefaultStreamTimeoutMinutes
	}
	return s, o, nil
}

func loadJSON(ctx context.Context, repo repositories.SettingsRepository, key string, v any) error {
	row, err := repo.Get(ctx, key)
	if errors.Is(err, repositories.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("selfbackup: load %s: %w", key, err)
	}
	if err := json.Unmarshal([]byte(row.Value), v); err != nil {
		return fmt.Errorf("selfbackup: unreadable %s: %w", key, err)
	}
	return nil
}

func saveJSON(ctx context.Context, repo repositories.SettingsRepository, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := repo.Set(ctx, key, db.EncryptedString(b)); err != nil {
		return fmt.Errorf("selfbackup: save %s: %w", key, err)
	}
	return nil
}

// SaveSettings stores s. ConfiguredAt is set to now when the destination or
// the schedule changed, or when the self-backup was just enabled.
func SaveSettings(ctx context.Context, repo repositories.SettingsRepository, s Settings, now time.Time) (Settings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	old, _, err := LoadSettings(ctx, repo)
	if err != nil {
		return Settings{}, err
	}
	if s.StreamTimeoutMinutes == 0 {
		s.StreamTimeoutMinutes = DefaultStreamTimeoutMinutes
	}
	s.ConfiguredAt = old.ConfiguredAt
	if s.ConfiguredAt == nil || s.Enabled != old.Enabled || s.Schedule != old.Schedule || !sameID(s.DestinationID, old.DestinationID) {
		t := now.UTC().Truncate(time.Second)
		s.ConfiguredAt = &t
	}
	if err := saveJSON(ctx, repo, KeyConfig, s); err != nil {
		return Settings{}, err
	}
	return s, nil
}

// saveOutcome records the result of a finished self-backup job, keeping the
// time of the last success when this run did not succeed.
func saveOutcome(ctx context.Context, repo repositories.SettingsRepository, jobID uuid.UUID, status, errMsg string, at time.Time) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	_, o, err := LoadSettings(ctx, repo)
	if err != nil {
		return err
	}
	t := at.UTC().Truncate(time.Second)
	o.LastRunAt, o.LastStatus, o.LastError, o.LastJobID = &t, status, errMsg, jobID.String()
	if status == "succeeded" {
		o.LastSuccessAt = &t
	}
	return saveJSON(ctx, repo, KeyOutcome, o)
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
