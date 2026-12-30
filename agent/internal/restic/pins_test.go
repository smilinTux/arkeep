package restic

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/shared/retention"
)

func TestForgetDryRunArgs(t *testing.T) {
	policy := RetentionPolicy{Daily: 7, Options: retention.Options{KeepTags: []string{"keep"}}, Prune: retention.Prune{MaxUnused: "5%"}}
	args, err := buildForgetArgs(policy, []string{"policy:abc"})
	if err != nil {
		t.Fatal(err)
	}
	want := "forget --json --group-by paths,tags --tag policy:abc --keep-daily 7 --keep-tag keep --dry-run --no-lock"
	if got := strings.Join(forgetDryRunArgs(args), " "); got != want {
		t.Errorf("dry run = %q, want %q", got, want)
	}
}

func TestBuildForgetIDsArgs(t *testing.T) {
	// restic takes a forget without IDs for one of every snapshot.
	if got := buildForgetIDsArgs(nil, retention.Prune{}); len(got) != 0 {
		t.Errorf("without IDs = %v, want no command", got)
	}
	got := buildForgetIDsArgs([]string{"aa", "bb"}, retention.Prune{MaxUnused: "5%"})
	if want := [][]string{{"forget", "--json", "--prune", "--max-unused", "5%", "--cleanup-cache", "aa", "bb"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
	got = buildForgetIDsArgs([]string{"aa"}, retention.Prune{Separate: true, MaxUnused: "5%"})
	if want := [][]string{{"forget", "--json", "--cleanup-cache", "aa"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("args with a separate prune = %v, want %v", got, want)
	}

	ids := make([]string, 2*maxForgetIDs+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%064x", i)
	}
	got = buildForgetIDsArgs(ids, retention.Prune{})
	var seen []string
	for i, args := range got {
		if prunes := strings.Contains(strings.Join(args, " "), "--prune"); prunes != (i == len(got)-1) {
			t.Errorf("command %d of %d prunes: %v, want only the last one to", i+1, len(got), prunes)
		}
		for _, a := range args {
			if len(a) == 64 {
				seen = append(seen, a)
			}
		}
	}
	if len(got) != 3 || !reflect.DeepEqual(seen, ids) {
		t.Errorf("%d commands with %d IDs, want 3 with all %d", len(got), len(seen), len(ids))
	}
}

func TestKeepPinned(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	groups := []ForgetGroup{{Keep: []SnapshotInfo{{ID: "kept"}}, Remove: []SnapshotInfo{{ID: a}, {ID: b}}}}
	keepPinned(groups, retention.Options{Pinned: []string{a[:8]}})
	if g := groups[0]; len(g.Keep) != 2 || g.Keep[1].ID != a || len(g.Remove) != 1 || g.Remove[0].ID != b {
		t.Errorf("groups = %+v, want the pinned one kept", groups)
	}
}
