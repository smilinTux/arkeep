// Package retention holds the retention settings of a destination that the
// server validates and stores and the agent validates again and turns into
// restic arguments.
package retention

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Options are the keep rules of a destination beyond the keep-last/hourly/
// daily/weekly/monthly/yearly counts: restic forget's --keep-within* and
// --keep-tag. The zero value adds nothing, which is the behaviour of a
// destination saved before these options existed. Its JSON form is part of
// the "retention" field of the retention sweep payload. It holds no secret.
type Options struct {
	// Within keeps every snapshot made within this duration of the newest
	// one (--keep-within), e.g. "30d" or "1y6m". Empty means no such rule.
	Within string `json:"within,omitempty"`
	// WithinHourly..WithinYearly keep the last snapshot of each hour, day,
	// week, month or year within the duration (--keep-within-hourly etc.).
	WithinHourly  string `json:"within_hourly,omitempty"`
	WithinDaily   string `json:"within_daily,omitempty"`
	WithinWeekly  string `json:"within_weekly,omitempty"`
	WithinMonthly string `json:"within_monthly,omitempty"`
	WithinYearly  string `json:"within_yearly,omitempty"`
	// KeepTags keeps every snapshot that carries one of these tags
	// (--keep-tag, once per tag), whatever the other rules say.
	KeepTags []string `json:"keep_tags,omitempty"`
	// Pinned are the restic IDs of the snapshots someone pinned: they are
	// never forgotten, whatever the rules say. It is not a rule of its own:
	// the server fills it in for each sweep and preview.
	Pinned []string `json:"pinned,omitempty"`
}

// maxKeepTags caps the tags of KeepTags.
const maxKeepTags = 20

var (
	// A restic duration, as restic prints it: years, months, days and hours,
	// each optional, in this order, e.g. "1y6m", "30d", "48h".
	durationRe = regexp.MustCompile(`^(?:([0-9]{1,5})y)?(?:([0-9]{1,5})m)?(?:([0-9]{1,5})d)?(?:([0-9]{1,5})h)?$`)
	// A full snapshot ID, or the short form restic prints. Same rule as
	// shared/repair.
	snapshotIDRe = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
	// Tags such as "policy:<id>" or "keep". No comma: restic reads "a,b" in
	// one --keep-tag as "a and b". Same rule as shared/repair.
	keepTagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@+=-]{0,254}$`)
	// restic prune --max-unused: "unlimited", a whole percentage of the
	// repository size, or a size in bytes with an optional k/m/g/t suffix.
	maxUnusedRe = regexp.MustCompile(`^(?:unlimited|(?:100|[0-9]{1,2})%|[0-9]{1,15}[kKmMgGtT]?)$`)
)

// IsPinned reports whether the snapshot with this full restic ID is pinned.
func (o Options) IsPinned(id string) bool {
	for _, p := range o.Pinned {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

// IsZero reports whether o adds no keep rule.
func (o Options) IsZero() bool {
	return !o.HasWithin() && len(o.KeepTags) == 0
}

// HasWithin reports whether o has at least one --keep-within* rule. Such a
// rule keeps snapshots on its own, like a non-zero keep count; --keep-tag
// alone does not count as one, since restic would then remove every
// snapshot without the tag.
func (o Options) HasWithin() bool {
	for _, d := range o.durations() {
		if d.value != "" {
			return true
		}
	}
	return false
}

type namedDuration struct {
	name, value string
}

func (o Options) durations() []namedDuration {
	return []namedDuration{
		{"within", o.Within},
		{"within_hourly", o.WithinHourly},
		{"within_daily", o.WithinDaily},
		{"within_weekly", o.WithinWeekly},
		{"within_monthly", o.WithinMonthly},
		{"within_yearly", o.WithinYearly},
	}
}

// Validate checks every duration and tag, which come from the user, and the
// IDs of the pinned snapshots.
func (o Options) Validate() error {
	for _, d := range o.durations() {
		if d.value == "" {
			continue
		}
		if err := ValidateDuration(d.value); err != nil {
			return fmt.Errorf("retention %s: %w", d.name, err)
		}
	}
	if len(o.KeepTags) > maxKeepTags {
		return fmt.Errorf("at most %d retention keep tags", maxKeepTags)
	}
	seen := make(map[string]bool, len(o.KeepTags))
	for _, tag := range o.KeepTags {
		if !keepTagRe.MatchString(tag) {
			return fmt.Errorf("invalid retention keep tag %q: expected letters, digits and '.', '_', ':', '@', '+', '=', '-', starting with a letter or digit", tag)
		}
		if seen[tag] {
			return fmt.Errorf("duplicate retention keep tag %q", tag)
		}
		seen[tag] = true
	}
	for _, id := range o.Pinned {
		if !snapshotIDRe.MatchString(id) {
			return fmt.Errorf("invalid ID of a pinned snapshot %q", id)
		}
	}
	return nil
}

// ValidateDuration checks a restic duration such as "30d" or "1y6m": years,
// months, days and hours in this order, at least one of them above zero.
func ValidateDuration(s string) error {
	m := durationRe.FindStringSubmatch(s)
	if s == "" || m == nil {
		return fmt.Errorf("invalid duration %q: expected years, months, days and hours such as 30d, 1y6m or 48h", s)
	}
	for _, n := range m[1:] {
		if v, err := strconv.Atoi(n); err == nil && v > 0 {
			return nil
		}
	}
	return fmt.Errorf("invalid duration %q: it must be longer than zero", s)
}

// Prune says how a destination's retention frees the space of the snapshots
// it forgets. The zero value is restic forget --prune with restic's own
// defaults on every sweep, the behaviour before these settings existed. Its
// JSON form is the "prune" field of the retention sweep payload.
type Prune struct {
	// Separate runs forget without --prune: a prune job on the destination's
	// own prune schedule frees the space instead, so forget can run often
	// without repacking the repository every time.
	Separate bool `json:"separate,omitempty"`
	// MaxUnused is restic's --max-unused: how much unused space prune may
	// leave in the repository to avoid repacking ("5%", "10G",
	// "unlimited"). Empty uses restic's default.
	MaxUnused string `json:"max_unused,omitempty"`
}

// IsZero reports whether p is today's forget --prune with restic's defaults.
func (p Prune) IsZero() bool {
	return !p.Separate && p.MaxUnused == ""
}

// Validate checks MaxUnused, which comes from the user.
func (p Prune) Validate() error {
	return ValidateMaxUnused(p.MaxUnused)
}

// ValidateMaxUnused checks a value of restic prune --max-unused. Empty is
// valid and means restic's default.
func ValidateMaxUnused(s string) error {
	if s == "" || maxUnusedRe.MatchString(s) {
		return nil
	}
	return errors.New(`invalid prune max_unused: expected a percentage such as "5%", a size such as "10G", or "unlimited"`)
}
