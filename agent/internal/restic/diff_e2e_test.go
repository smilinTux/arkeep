package restic_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
)

// TestDiff backs a tree up, damages it (a changed file, a removed file and a
// removed link, an extra file, a mode change) and backs it up again, then
// compares the two snapshots.
func TestDiff(t *testing.T) {
	w, dest, src, first, _ := backedUp(t)
	restictest.DamageTree(t, src)
	res, err := w.Backup(context.Background(), dest, restic.BackupOptions{Sources: []string{src}}, nil)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	second := res.SnapshotID
	ctx := context.Background()

	d, err := w.Diff(ctx, dest, first, second, 1000, 500)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	byPath := map[string]restic.DiffChange{}
	for _, c := range d.Changes {
		byPath[c.Path] = c
	}
	want := map[string]string{
		filepath.Join(src, "a.txt"):                            "modified",
		filepath.Join(src, "extra.txt"):                        "added",
		filepath.Join(src, "nested", "deep", "er", "file.bin"): "removed",
		filepath.Join(src, "link-to-a"):                        "removed",
	}
	if len(d.Changes) != len(want) {
		t.Errorf("changes = %+v, want %d (a mode change is not a change)", d.Changes, len(want))
	}
	for p, kind := range want {
		if byPath[p].Kind != kind {
			t.Errorf("%s: kind %q, want %q", p, byPath[p].Kind, kind)
		}
	}
	a := byPath[filepath.Join(src, "a.txt")]
	if a.Type != "file" || a.SizeBefore == nil || *a.SizeBefore != 13 || a.SizeAfter == nil || *a.SizeAfter != 8 {
		t.Errorf("a.txt = %+v, want a file of 13 then 8 bytes", a)
	}
	bin := byPath[filepath.Join(src, "nested", "deep", "er", "file.bin")]
	if bin.SizeBefore == nil || *bin.SizeBefore != 3<<20 || bin.SizeAfter != nil {
		t.Errorf("file.bin = %+v, want 3 MiB before and nothing after", bin)
	}
	if link := byPath[filepath.Join(src, "link-to-a")]; link.Type != "symlink" {
		t.Errorf("link-to-a type = %q, want symlink", link.Type)
	}
	if d.Counts["added"] != 1 || d.Counts["removed"] != 2 || d.Counts["modified"] != 1 || d.Truncated {
		t.Errorf("counts = %v (truncated %v)", d.Counts, d.Truncated)
	}
	if d.Added.Files != 1 || d.Removed.Bytes == 0 {
		t.Errorf("stats added %+v removed %+v", d.Added, d.Removed)
	}

	d, err = w.Diff(ctx, dest, first, second, 2, 1)
	if err != nil {
		t.Fatalf("Diff capped: %v", err)
	}
	if len(d.Changes) != 2 || !d.Truncated || d.Counts["removed"] != 2 {
		t.Errorf("capped diff = %+v, want 2 of 4 changes listed and all counted", d)
	}
	if d.Changes[0].Type == "" || d.Changes[1].Type != "" {
		t.Errorf("capped sizes = %+v, want only the first looked up", d.Changes)
	}

	if _, err := w.Diff(ctx, dest, first, "deadbeef", 10, 10); err == nil {
		t.Error("Diff with an unknown snapshot succeeded")
	}
}
