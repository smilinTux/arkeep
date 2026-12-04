package selfbackup

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// Setting keys. The self-backup keeps its configuration and its last outcome
// in the settings table, so the status survives job-log retention.
const (
	KeyEnabled       = "self_backup.enabled"
	KeyDestinationID = "self_backup.destination_id"
	KeySchedule      = "self_backup.schedule"
	KeyKeepLast      = "self_backup.keep_last"
	KeyConfiguredAt  = "self_backup.configured_at"

	KeyLastRunAt     = "self_backup.last_run_at"
	KeyLastStatus    = "self_backup.last_status"
	KeyLastError     = "self_backup.last_error"
	KeyLastJobID     = "self_backup.last_job_id"
	KeyLastSuccessAt = "self_backup.last_success_at"

	keyPrefix = "self_backup."
)

// Limits on KeepLast. The archive is small next to the repository, and a
// low floor keeps one bad run from leaving a single copy.
const (
	MinKeepLast     = 1
	MaxKeepLast     = 365
	DefaultKeepLast = 14
	DefaultSchedule = "30 2 * * *"
)

// Settings is the self-backup configuration an admin saves.
type Settings struct {
	Enabled       bool       `json:"enabled"`
	DestinationID *uuid.UUID `json:"destination_id"`
	Schedule      string     `json:"schedule"`
	KeepLast      int        `json:"keep_last"`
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
// empty or invalid.
func (s Settings) NextRun(t time.Time) *time.Time {
	if s.Schedule == "" {
		return nil
	}
	sched, err := cronParser.Parse(s.Schedule)
	if err != nil {
		return nil
	}
	next := sched.Next(t).UTC()
	return &next
}

// LoadSettings reads the saved settings, with defaults for missing keys.
func LoadSettings(ctx context.Context, repo repositories.SettingsRepository) (Settings, Outcome, error) {
	rows, err := repo.GetMany(ctx, keyPrefix)
	if err != nil {
		return Settings{}, Outcome{}, fmt.Errorf("selfbackup: load settings: %w", err)
	}
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		m[r.Key] = string(r.Value)
	}

	s := Settings{
		Enabled:      m[KeyEnabled] == "true",
		Schedule:     DefaultSchedule,
		KeepLast:     DefaultKeepLast,
		ConfiguredAt: parseTime(m[KeyConfiguredAt]),
	}
	if v, ok := m[KeySchedule]; ok {
		s.Schedule = v
	}
	if n, err := strconv.Atoi(m[KeyKeepLast]); err == nil && n > 0 {
		s.KeepLast = n
	}
	if id, err := uuid.Parse(m[KeyDestinationID]); err == nil {
		s.DestinationID = &id
	}

	o := Outcome{
		LastRunAt:     parseTime(m[KeyLastRunAt]),
		LastStatus:    m[KeyLastStatus],
		LastError:     m[KeyLastError],
		LastJobID:     m[KeyLastJobID],
		LastSuccessAt: parseTime(m[KeyLastSuccessAt]),
	}
	return s, o, nil
}

// SaveSettings stores s. ConfiguredAt is set to now when the destination or
// the schedule changed, or when the self-backup was just enabled.
func SaveSettings(ctx context.Context, repo repositories.SettingsRepository, s Settings, now time.Time) (Settings, error) {
	old, _, err := LoadSettings(ctx, repo)
	if err != nil {
		return Settings{}, err
	}
	s.ConfiguredAt = old.ConfiguredAt
	if s.ConfiguredAt == nil || s.Enabled != old.Enabled || s.Schedule != old.Schedule || !sameID(s.DestinationID, old.DestinationID) {
		t := now.UTC().Truncate(time.Second)
		s.ConfiguredAt = &t
	}

	dest := ""
	if s.DestinationID != nil {
		dest = s.DestinationID.String()
	}
	values := map[string]string{
		KeyEnabled:       strconv.FormatBool(s.Enabled),
		KeyDestinationID: dest,
		KeySchedule:      s.Schedule,
		KeyKeepLast:      strconv.Itoa(s.KeepLast),
		KeyConfiguredAt:  formatTime(s.ConfiguredAt),
	}
	for k, v := range values {
		if err := repo.Set(ctx, k, db.EncryptedString(v)); err != nil {
			return Settings{}, fmt.Errorf("selfbackup: save %s: %w", k, err)
		}
	}
	return s, nil
}

// saveOutcome records the result of a finished self-backup job.
func saveOutcome(ctx context.Context, repo repositories.SettingsRepository, jobID uuid.UUID, status, errMsg string, at time.Time) error {
	ts := formatTime(&at)
	values := map[string]string{
		KeyLastRunAt:  ts,
		KeyLastStatus: status,
		KeyLastError:  errMsg,
		KeyLastJobID:  jobID.String(),
	}
	if status == "succeeded" {
		values[KeyLastSuccessAt] = ts
	}
	for k, v := range values {
		if err := repo.Set(ctx, k, db.EncryptedString(v)); err != nil {
			return fmt.Errorf("selfbackup: save %s: %w", k, err)
		}
	}
	return nil
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func parseTime(v string) *time.Time {
	if v == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func formatTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
