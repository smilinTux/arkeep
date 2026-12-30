package restic

import (
	"context"

	"github.com/arkeep-io/arkeep/shared/retention"
)

// maxForgetIDs is how many snapshot IDs one restic forget gets: a full ID is
// 64 characters and Windows caps a command line at 32,767.
const maxForgetIDs = 400

// runForget runs a restic forget whose arguments apply the keep rules of
// policy. restic has no way to spare one snapshot by its ID (--keep-tag needs
// a tag, and adding one gives the snapshot a new ID), so with pinned
// snapshots it asks restic what the rules would remove, and then forgets
// those by ID, without the pinned ones. The keep rules count a pinned
// snapshot like any other.
func (w *Wrapper) runForget(ctx context.Context, dest Destination, args []string, policy RetentionPolicy) error {
	if len(policy.Options.Pinned) == 0 {
		return w.run(ctx, dest, args)
	}
	out, err := w.output(ctx, dest, forgetDryRunArgs(args))
	if err != nil {
		return err
	}
	groups, err := parseForgetGroups(out)
	if err != nil {
		return err
	}
	keepPinned(groups, policy.Options)
	var ids []string
	for _, g := range groups {
		for _, s := range g.Remove {
			ids = append(ids, s.ID)
		}
	}
	for _, args := range buildForgetIDsArgs(ids, policy.Prune) {
		if err := w.run(ctx, dest, args); err != nil {
			return err
		}
	}
	return nil
}

// forgetDryRunArgs turns the arguments of a restic forget into those of its
// dry run: without --prune and its options, whose dry run would read the
// whole repository index for nothing.
func forgetDryRunArgs(args []string) []string {
	out := make([]string, 0, len(args)+2)
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--prune", "--cleanup-cache":
		case "--max-unused":
			i++ // and its value
		default:
			out = append(out, args[i])
		}
	}
	return append(out, "--dry-run", "--no-lock")
}

// keepPinned moves the pinned snapshots of each group from Remove to Keep.
func keepPinned(groups []ForgetGroup, opts retention.Options) {
	if len(opts.Pinned) == 0 {
		return
	}
	for i := range groups {
		var remove []SnapshotInfo
		for _, s := range groups[i].Remove {
			if opts.IsPinned(s.ID) {
				groups[i].Keep = append(groups[i].Keep, s)
			} else {
				remove = append(remove, s)
			}
		}
		groups[i].Remove = remove
	}
}

// buildForgetIDsArgs returns the restic forget commands that forget the
// snapshots ids and nothing else: none at all without IDs, since restic reads
// a forget without IDs as one of every snapshot. Only the last one prunes.
func buildForgetIDsArgs(ids []string, prune retention.Prune) [][]string {
	var cmds [][]string
	for len(ids) > 0 {
		n := min(len(ids), maxForgetIDs)
		args := []string{"forget", "--json"}
		if n == len(ids) {
			if !prune.Separate {
				args = append(args, "--prune")
				if prune.MaxUnused != "" {
					args = append(args, "--max-unused", prune.MaxUnused)
				}
			}
			args = append(args, "--cleanup-cache")
		}
		cmds = append(cmds, append(args, ids[:n]...))
		ids = ids[n:]
	}
	return cmds
}
