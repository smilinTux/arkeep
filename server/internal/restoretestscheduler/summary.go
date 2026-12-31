package restoretestscheduler

import (
	"time"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// Summary is what the restore tests say about a policy as a whole.
type Summary struct {
	// Status is the worst of the last results (restoretest.Status*), "" while
	// no destination has been tested.
	Status string
	// TestedAt is when the most recent test ended, nil if none has.
	TestedAt *time.Time
	// PassedAt is since when every destination has a test that passed: the
	// oldest of their last passed tests, nil while one never passed.
	PassedAt *time.Time
}

// Summarize sums up the last restore tests of a policy's destinations. A
// disabled destination is not tested, so it does not count.
func Summarize(destinations []repositories.PolicyDestinationWithName) Summary {
	var s Summary
	passed := true
	for i := range destinations {
		d := &destinations[i]
		if !d.DestinationEnabled {
			continue
		}
		if d.LastRestoreTestStatus != "" {
			if s.Status == "" {
				s.Status = restoretest.StatusPassed
			}
			s.Status = restoretest.Worse(s.Status, d.LastRestoreTestStatus)
		}
		if at := d.LastRestoreTestAt; at != nil && (s.TestedAt == nil || at.After(*s.TestedAt)) {
			s.TestedAt = at
		}
		if at := d.LastRestoreTestPassedAt; at == nil {
			passed = false
		} else if s.PassedAt == nil || at.Before(*s.PassedAt) {
			s.PassedAt = at
		}
	}
	if !passed {
		s.PassedAt = nil
	}
	return s
}
