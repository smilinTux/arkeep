package restic_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
	"github.com/arkeep-io/arkeep/shared/retention"
)

// taggedRepo is a repository holding two snapshots of policy "abc" that also
// carry the tag "keep" and two that do not, all of the same path.
func taggedRepo(t *testing.T) (*restic.Wrapper, restic.Destination) {
	t.Helper()
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	src := filepath.Join(t.TempDir(), "src")
	restictest.WriteTree(t, src)
	for i, tags := range [][]string{{"policy:abc", "keep"}, {"policy:abc", "keep"}, {"policy:abc"}, {"policy:abc"}} {
		// New content each time, so a forgotten snapshot leaves data to prune.
		if err := os.WriteFile(filepath.Join(src, "changing.txt"), []byte{byte(i), 1, 2, 3}, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Backup(context.Background(), dest, restic.BackupOptions{Sources: []string{src}, Tags: tags}, nil); err != nil {
			t.Fatalf("backup: %v", err)
		}
	}
	return w, dest
}

func snapshotCount(t *testing.T, w *restic.Wrapper, dest restic.Destination) int {
	t.Helper()
	snaps, err := w.Snapshots(context.Background(), dest)
	if err != nil {
		t.Fatalf("snapshots: %v", err)
	}
	return len(snaps)
}

// TestForget_KeepTag keeps every snapshot carrying the keep tag, where
// keep-last alone keeps one snapshot per group.
func TestForget_KeepTag(t *testing.T) {
	w, dest := taggedRepo(t)
	policy := restic.RetentionPolicy{Last: 1, Options: retention.Options{KeepTags: []string{"keep"}}}
	if err := w.Forget(context.Background(), dest, policy, []string{"policy:abc"}); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if got := snapshotCount(t, w, dest); got != 3 {
		t.Errorf("snapshots after forget with --keep-tag keep = %d, want 3 (both tagged ones and the latest other)", got)
	}

	w, dest = taggedRepo(t)
	if err := w.Forget(context.Background(), dest, restic.RetentionPolicy{Last: 1}, []string{"policy:abc"}); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if got := snapshotCount(t, w, dest); got != 2 {
		t.Errorf("snapshots after forget without --keep-tag = %d, want 2 (the latest of each group)", got)
	}
}

// TestForget_KeepWithin keeps everything made within a day of the newest
// snapshot: all four here.
func TestForget_KeepWithin(t *testing.T) {
	w, dest := taggedRepo(t)
	policy := restic.RetentionPolicy{Options: retention.Options{Within: "1d"}}
	if err := w.Forget(context.Background(), dest, policy, []string{"policy:abc"}); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if got := snapshotCount(t, w, dest); got != 4 {
		t.Errorf("snapshots after forget --keep-within 1d = %d, want all 4", got)
	}
}

// TestForget_SeparatePrune forgets without pruning, then prunes on its own:
// the repository passes a check after each step.
func TestForget_SeparatePrune(t *testing.T) {
	w, dest := taggedRepo(t)
	ctx := context.Background()
	prune := retention.Prune{Separate: true, MaxUnused: "0%"}
	if err := w.Forget(ctx, dest, restic.RetentionPolicy{Last: 1, Prune: prune}, []string{"policy:abc"}); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if got := snapshotCount(t, w, dest); got != 2 {
		t.Fatalf("snapshots after forget = %d, want 2", got)
	}
	// The bytes of the repository's pack files: forget leaves them, prune
	// with --max-unused 0% removes what only the forgotten snapshots used.
	dataBytes := func() int64 {
		var total int64
		err := filepath.WalkDir(filepath.Join(dest.RepoURL, "data"), func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return total
	}
	before := dataBytes()
	if err := w.Prune(ctx, dest, prune); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if after := dataBytes(); after >= before {
		t.Errorf("pack bytes after prune = %d, before = %d: want fewer, forget left the data for prune", after, before)
	}
	if _, err := w.Check(ctx, dest, restic.CheckOptions{Mode: restic.CheckModeFull}, nil); err != nil {
		t.Errorf("check after prune: %v", err)
	}
}

// TestForget_Pinned: a sweep by policy and one of the whole repository, with
// and without a prune of their own, spare the pinned snapshot, which stays
// restorable, and remove exactly the others the rules remove. The preview says
// the same.
func TestForget_Pinned(t *testing.T) {
	ctx := context.Background()
	repository := retention.RepositorySweep{GroupBy: "host,paths"}
	for name, forget := range map[string]func(*restic.Wrapper, restic.Destination, restic.RetentionPolicy) error{
		"policy": func(w *restic.Wrapper, d restic.Destination, p restic.RetentionPolicy) error {
			return w.Forget(ctx, d, p, []string{"policy:abc"})
		},
		"repository": func(w *restic.Wrapper, d restic.Destination, p restic.RetentionPolicy) error {
			return w.ForgetRepository(ctx, d, p, repository)
		},
	} {
		for _, separate := range []bool{false, true} {
			w, dest := taggedRepo(t)
			before, err := w.Snapshots(ctx, dest)
			if err != nil || len(before) != 4 {
				t.Fatalf("snapshots = %d (%v)", len(before), err)
			}
			pinned := before[0].ID
			policy := restic.RetentionPolicy{Last: 1, Options: retention.Options{Pinned: []string{pinned}}, Prune: retention.Prune{Separate: separate}}

			groups, err := w.ForgetPreview(ctx, dest, policy, repository)
			if err != nil || len(groups) != 1 || len(groups[0].Keep) != 2 || len(groups[0].Remove) != 2 {
				t.Fatalf("preview = %+v (%v), want 2 kept and 2 removed", groups, err)
			}

			if err := forget(w, dest, policy); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			// By policy the snapshots with and without the tag "keep" are two
			// groups, each keeping its latest.
			want := map[string]bool{pinned: true, before[3].ID: true}
			if name == "policy" {
				want[before[1].ID] = true
			}
			after, err := w.Snapshots(ctx, dest)
			if err != nil || len(after) != len(want) {
				t.Fatalf("%s, separate prune %v: %d snapshots left (%v), want %d", name, separate, len(after), err, len(want))
			}
			for _, s := range after {
				if !want[s.ID] {
					t.Errorf("%s: snapshot %s was kept", name, s.ID)
				}
			}
			// Nothing is left to remove: the next sweep changes nothing.
			if err := forget(w, dest, policy); err != nil {
				t.Fatalf("%s, second sweep: %v", name, err)
			}
			if got := snapshotCount(t, w, dest); got != len(want) {
				t.Errorf("%s: %d snapshots after a second sweep, want %d", name, got, len(want))
			}
			if _, err := w.Check(ctx, dest, restic.CheckOptions{Mode: restic.CheckModeFull}, nil); err != nil {
				t.Errorf("check: %v", err)
			}
		}
	}
}
