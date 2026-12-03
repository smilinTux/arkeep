package destutil

import (
	"encoding/json"
	"fmt"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/shared/retention"
)

// RetentionOptions returns the keep-within and keep-tag rules of dest. A
// keep tags column that is not a JSON array of strings is an error: a sweep
// must refuse to run rather than forget the snapshots those tags protect.
func RetentionOptions(dest *db.Destination) (retention.Options, error) {
	o := retention.Options{
		Within:        dest.RetentionWithin,
		WithinHourly:  dest.RetentionWithinHourly,
		WithinDaily:   dest.RetentionWithinDaily,
		WithinWeekly:  dest.RetentionWithinWeekly,
		WithinMonthly: dest.RetentionWithinMonthly,
		WithinYearly:  dest.RetentionWithinYearly,
	}
	if dest.RetentionKeepTags != "" {
		if err := json.Unmarshal([]byte(dest.RetentionKeepTags), &o.KeepTags); err != nil {
			return retention.Options{}, fmt.Errorf("invalid retention keep tags of destination %s: %w", dest.ID, err)
		}
	}
	if len(o.KeepTags) == 0 {
		o.KeepTags = nil
	}
	return o, nil
}

// EncodeKeepTags is the RetentionKeepTags column value of tags.
func EncodeKeepTags(tags []string) string {
	if len(tags) == 0 {
		return "[]"
	}
	raw, _ := json.Marshal(tags) // a []string always marshals
	return string(raw)
}

// RetentionPrune returns how the retention of dest frees space: inline with
// every sweep unless it has its own prune schedule.
func RetentionPrune(dest *db.Destination) retention.Prune {
	return retention.Prune{Separate: dest.PruneSchedule != "", MaxUnused: dest.PruneMaxUnused}
}

// UsesRetentionOptions reports whether dest uses a retention setting that an
// agent without the retention_options capability would ignore: a
// keep-within or keep-tag rule, a prune schedule or a max unused. Such an
// agent would then forget more than the destination asks to keep, or report
// a prune it never ran.
func UsesRetentionOptions(dest *db.Destination) bool {
	o, err := RetentionOptions(dest)
	// A corrupt keep tags column counts as used: never send it to an agent
	// that could not refuse it.
	return err != nil || !o.IsZero() || !RetentionPrune(dest).IsZero()
}
