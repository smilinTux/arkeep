package restoretestscheduler

import (
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

func TestSummarize(t *testing.T) {
	day := func(d int) *time.Time {
		at := time.Date(2026, 12, d, 5, 0, 0, 0, time.UTC)
		return &at
	}
	dest := func(status string, at, passed *time.Time) repositories.PolicyDestinationWithName {
		return repositories.PolicyDestinationWithName{
			DestinationEnabled: true,
			PolicyDestination: db.PolicyDestination{
				LastRestoreTestStatus: status, LastRestoreTestAt: at, LastRestoreTestPassedAt: passed,
			},
		}
	}
	disabled := dest(restoretest.StatusFailed, day(30), nil)
	disabled.DestinationEnabled = false

	for _, tt := range []struct {
		name         string
		destinations []repositories.PolicyDestinationWithName
		status       string
		tested       *time.Time
		passed       *time.Time
	}{
		{"no destination", nil, "", nil, nil},
		{"never tested", []repositories.PolicyDestinationWithName{dest("", nil, nil)}, "", nil, nil},
		{"all passed: the oldest pass counts", []repositories.PolicyDestinationWithName{
			dest(restoretest.StatusPassed, day(20), day(20)), dest(restoretest.StatusPassed, day(13), day(13)),
		}, restoretest.StatusPassed, day(20), day(13)},
		{"the worst result counts", []repositories.PolicyDestinationWithName{
			dest(restoretest.StatusFailed, day(20), day(6)), dest(restoretest.StatusSkippedSize, day(21), day(14)),
		}, restoretest.StatusFailed, day(21), day(6)},
		{"one never passed", []repositories.PolicyDestinationWithName{
			dest(restoretest.StatusPassed, day(20), day(20)), dest(restoretest.StatusSkippedDisk, day(20), nil),
		}, restoretest.StatusSkippedDisk, day(20), nil},
		{"one never tested", []repositories.PolicyDestinationWithName{
			dest(restoretest.StatusPassed, day(20), day(20)), dest("", nil, nil),
		}, restoretest.StatusPassed, day(20), nil},
		{"a disabled one does not count", []repositories.PolicyDestinationWithName{
			dest(restoretest.StatusPassed, day(20), day(20)), disabled,
		}, restoretest.StatusPassed, day(20), day(20)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := Summarize(tt.destinations)
			if got.Status != tt.status || !sameTime(got.TestedAt, tt.tested) || !sameTime(got.PassedAt, tt.passed) {
				t.Errorf("Summarize = %q %v %v, want %q %v %v", got.Status, got.TestedAt, got.PassedAt, tt.status, tt.tested, tt.passed)
			}
		})
	}
}

func sameTime(a, b *time.Time) bool {
	return a == b || a != nil && b != nil && a.Equal(*b)
}
