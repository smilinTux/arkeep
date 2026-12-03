package api

import (
	"errors"
	"net/http"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/retentionscheduler"
	"github.com/arkeep-io/arkeep/shared/retention"
)

// retentionOptionsFields are a destination's keep rules beyond the keep
// counts and its prune settings, in the destination response and the create
// request:
//
//   - retention_within and retention_within_{hourly,daily,weekly,monthly,
//     yearly}: restic durations such as "30d" or "1y6m" (--keep-within*),
//     "" for no such rule
//   - retention_keep_tags: snapshots with one of these tags are always kept
//     (--keep-tag)
//   - prune_schedule: a cron expression; "" prunes with every retention
//     sweep, as before; otherwise the sweep only forgets and a prune job on
//     this schedule frees the space
//   - prune_max_unused: restic's --max-unused ("5%", "10G", "unlimited"),
//     "" for restic's default
type retentionOptionsFields struct {
	RetentionWithin        string   `json:"retention_within"`
	RetentionWithinHourly  string   `json:"retention_within_hourly"`
	RetentionWithinDaily   string   `json:"retention_within_daily"`
	RetentionWithinWeekly  string   `json:"retention_within_weekly"`
	RetentionWithinMonthly string   `json:"retention_within_monthly"`
	RetentionWithinYearly  string   `json:"retention_within_yearly"`
	RetentionKeepTags      []string `json:"retention_keep_tags"`
	PruneSchedule          string   `json:"prune_schedule"`
	PruneMaxUnused         string   `json:"prune_max_unused"`
}

// retentionOptionsOf returns the fields of d. A corrupt keep tags column
// reads as no tags here; a sweep refuses to run with it.
func retentionOptionsOf(d *db.Destination) retentionOptionsFields {
	o, _ := destutil.RetentionOptions(d)
	return retentionOptionsFields{
		RetentionWithin:        d.RetentionWithin,
		RetentionWithinHourly:  d.RetentionWithinHourly,
		RetentionWithinDaily:   d.RetentionWithinDaily,
		RetentionWithinWeekly:  d.RetentionWithinWeekly,
		RetentionWithinMonthly: d.RetentionWithinMonthly,
		RetentionWithinYearly:  d.RetentionWithinYearly,
		RetentionKeepTags:      nonNilTags(o.KeepTags),
		PruneSchedule:          d.PruneSchedule,
		PruneMaxUnused:         d.PruneMaxUnused,
	}
}

func nonNilTags(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

func (f retentionOptionsFields) options() retention.Options {
	return retention.Options{
		Within:        f.RetentionWithin,
		WithinHourly:  f.RetentionWithinHourly,
		WithinDaily:   f.RetentionWithinDaily,
		WithinWeekly:  f.RetentionWithinWeekly,
		WithinMonthly: f.RetentionWithinMonthly,
		WithinYearly:  f.RetentionWithinYearly,
		KeepTags:      f.RetentionKeepTags,
	}
}

// hasWithin reports whether f has a keep-within rule, which keeps snapshots
// on its own like a keep count.
func (f retentionOptionsFields) hasWithin() bool {
	return f.options().HasWithin()
}

// validate checks every field, which come from the user.
func (f retentionOptionsFields) validate() error {
	if err := f.options().Validate(); err != nil {
		return err
	}
	if f.PruneSchedule != "" {
		if err := validateSchedule(f.PruneSchedule); err != nil {
			return errors.New("prune_schedule: " + err.Error())
		}
	}
	return retention.ValidateMaxUnused(f.PruneMaxUnused)
}

// applyTo stores f on d.
func (f retentionOptionsFields) applyTo(d *db.Destination) {
	d.RetentionWithin = f.RetentionWithin
	d.RetentionWithinHourly = f.RetentionWithinHourly
	d.RetentionWithinDaily = f.RetentionWithinDaily
	d.RetentionWithinWeekly = f.RetentionWithinWeekly
	d.RetentionWithinMonthly = f.RetentionWithinMonthly
	d.RetentionWithinYearly = f.RetentionWithinYearly
	d.RetentionKeepTags = destutil.EncodeKeepTags(f.RetentionKeepTags)
	d.PruneSchedule = f.PruneSchedule
	d.PruneMaxUnused = f.PruneMaxUnused
}

// touchesRetentionOptions reports whether the PATCH sets any of the keep
// rules beyond the counts or the prune settings.
func (req *updateDestinationRequest) touchesRetentionOptions() bool {
	return req.RetentionWithin != nil || req.RetentionWithinHourly != nil || req.RetentionWithinDaily != nil ||
		req.RetentionWithinWeekly != nil || req.RetentionWithinMonthly != nil || req.RetentionWithinYearly != nil ||
		req.RetentionKeepTags != nil || req.PruneSchedule != nil || req.PruneMaxUnused != nil
}

// applyRetentionOptions stores the options the PATCH sets on d, unvalidated:
// the caller validates the result.
func (req *updateDestinationRequest) applyRetentionOptions(d *db.Destination) {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&d.RetentionWithin, req.RetentionWithin)
	set(&d.RetentionWithinHourly, req.RetentionWithinHourly)
	set(&d.RetentionWithinDaily, req.RetentionWithinDaily)
	set(&d.RetentionWithinWeekly, req.RetentionWithinWeekly)
	set(&d.RetentionWithinMonthly, req.RetentionWithinMonthly)
	set(&d.RetentionWithinYearly, req.RetentionWithinYearly)
	set(&d.PruneSchedule, req.PruneSchedule)
	set(&d.PruneMaxUnused, req.PruneMaxUnused)
	if req.RetentionKeepTags != nil {
		d.RetentionKeepTags = destutil.EncodeKeepTags(*req.RetentionKeepTags)
	}
}

// checkRetentionOptions refuses, with a 400, settings of d that its
// maintenance agent would ignore (retentionscheduler.CheckRetentionOptions).
// It writes the error response and returns false when the request must stop.
func (h *DestinationHandler) checkRetentionOptions(w http.ResponseWriter, r *http.Request, d *db.Destination) bool {
	err := retentionscheduler.CheckRetentionOptions(r.Context(), h.agentRepo, d, *d.RetentionAgentID)
	if err == nil {
		return true
	}
	switch {
	case errors.Is(err, retentionscheduler.ErrRetentionOptionsUnsupported):
		ErrBadRequest(w, err.Error())
	case errors.Is(err, repositories.ErrNotFound):
		ErrBadRequest(w, "retention agent not found")
	default:
		h.logger.Error("failed to look up retention agent", zap.String("agent_id", d.RetentionAgentID.String()), zap.Error(err))
		ErrInternal(w)
	}
	return false
}
