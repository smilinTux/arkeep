package restic_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
)

// TestFindVersions backs a tree up three times (as written, damaged, then
// unchanged) and asks for a changed file, a deleted one and a file that never
// existed, plus a snapshot ID the repository does not have.
func TestFindVersions(t *testing.T) {
	w, dest, src, first, _ := backedUp(t)
	backup := func() string {
		res, err := w.Backup(context.Background(), dest, restic.BackupOptions{Sources: []string{src}}, nil)
		if err != nil {
			t.Fatalf("backup: %v", err)
		}
		return res.SnapshotID
	}
	restictest.DamageTree(t, src)
	second := backup()
	third := backup()
	ids := []string{third, "deadbeef", second, first}
	ctx := context.Background()

	got, err := w.FindVersions(ctx, dest, ids, filepath.Join(src, "a.txt"))
	if err != nil {
		t.Fatalf("FindVersions: %v", err)
	}
	if !slices.Equal(got.Missing, []string{"deadbeef"}) {
		t.Errorf("missing = %v, want [deadbeef]", got.Missing)
	}
	sizes := map[string]int64{}
	for _, v := range got.Versions {
		if v.Type != "file" || v.Mtime == "" {
			t.Errorf("version %+v, want a file with its mtime", v)
		}
		sizes[v.Snapshot] = v.Size
	}
	// "hello arkeep\n" first, "damaged\n" after.
	want := map[string]int64{first: 13, second: 8, third: 8}
	if len(sizes) != 3 || sizes[first] != want[first] || sizes[second] != want[second] || sizes[third] != want[third] {
		t.Errorf("sizes by snapshot = %v, want %v", sizes, want)
	}

	got, err = w.FindVersions(ctx, dest, []string{third, second, first}, filepath.Join(src, "nested", "deep", "er", "file.bin"))
	if err != nil {
		t.Fatalf("FindVersions deleted: %v", err)
	}
	if len(got.Versions) != 1 || got.Versions[0].Snapshot != first {
		t.Errorf("deleted file versions = %+v, want only the first snapshot", got.Versions)
	}

	got, err = w.FindVersions(ctx, dest, []string{third}, filepath.Join(src, "a.[t]xt"))
	if err != nil {
		t.Fatalf("FindVersions glob: %v", err)
	}
	if len(got.Versions) != 0 {
		t.Errorf("a path with glob characters matched %+v, want nothing", got.Versions)
	}
}
