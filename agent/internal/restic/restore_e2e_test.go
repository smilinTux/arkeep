package restic_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
)

// backedUp backs up a fresh fixture tree into a new local repository and
// returns everything a round-trip test needs.
func backedUp(t *testing.T) (w *restic.Wrapper, dest restic.Destination, src, snapID string, want restictest.Tree) {
	t.Helper()
	w = restictest.Wrapper(t)
	dest = restictest.NewInitializedLocalRepo(t)
	src = filepath.Join(t.TempDir(), "src")
	restictest.WriteTree(t, src)
	want = restictest.Capture(t, src)

	res, err := w.Backup(context.Background(), dest, restic.BackupOptions{Sources: []string{src}}, nil)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if res.SnapshotID == "" {
		t.Fatal("backup returned an empty snapshot id")
	}
	return w, dest, src, res.SnapshotID, want
}

func TestRestore_ToFolder_WholeSnapshot(t *testing.T) {
	w, dest, src, id, want := backedUp(t)
	target := t.TempDir()
	if _, err := w.Restore(context.Background(), dest, id, target, nil, nil, "", restic.RestoreOptions{}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restictest.AssertTreeMatches(t, want, filepath.Join(target, src))
}

func TestRestore_ToFolder_Latest(t *testing.T) {
	w, dest, src, _, want := backedUp(t)
	target := t.TempDir()
	if _, err := w.Restore(context.Background(), dest, "latest", target, nil, nil, "", restic.RestoreOptions{}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restictest.AssertTreeMatches(t, want, filepath.Join(target, src))
}

func TestRestore_ToFolder_IncludeFromLs(t *testing.T) {
	w, dest, src, id, want := backedUp(t)
	ctx := context.Background()

	entries, err := w.Ls(ctx, dest, id, src)
	if err != nil {
		t.Fatalf("ls: %v", err)
	}
	var include string
	for _, e := range entries {
		if filepath.Base(e.Path) == "dir with space" {
			include = e.Path
		}
	}
	if include == "" {
		t.Fatalf("ls did not return %q: %+v", "dir with space", entries)
	}

	target := t.TempDir()
	if _, err := w.Restore(ctx, dest, id, target, []string{include}, nil, "", restic.RestoreOptions{}); err != nil {
		t.Fatalf("restore: %v", err)
	}

	subWant := restictest.Tree{}
	for p, e := range want {
		if p == "dir with space" || strings.HasPrefix(p, "dir with space/") {
			subWant[p] = e
		}
	}
	if len(subWant) != 2 {
		t.Fatalf("fixture subset has %d entries, want 2", len(subWant))
	}
	// Only the included subtree may exist under the recreated source path.
	restictest.AssertTreeMatches(t, subWant, filepath.Join(target, src))
	for p := range restictest.Capture(t, filepath.Join(target, src)) {
		if p != "dir with space" && !strings.HasPrefix(p, "dir with space/") {
			t.Errorf("restored %q outside the included directory", p)
		}
	}
}

func TestRestore_InPlace(t *testing.T) {
	w, dest, src, id, want := backedUp(t)
	restictest.DamageTree(t, src)
	if _, err := w.Restore(context.Background(), dest, id, "/", nil, nil, "", restic.RestoreOptions{}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restictest.AssertTreeMatches(t, want, src, "extra.txt")
}

func TestRestore_IncludeMatchesNothing(t *testing.T) {
	w, dest, src, id, _ := backedUp(t)
	_, err := w.Restore(context.Background(), dest, id, t.TempDir(), []string{src + "/does-not-exist"}, nil, "", restic.RestoreOptions{})
	if !errors.Is(err, restic.ErrNothingRestored) {
		t.Fatalf("restore error = %v, want ErrNothingRestored", err)
	}
}

func TestRestore_ReturnsSummary(t *testing.T) {
	w, dest, _, id, want := backedUp(t)
	sum, err := w.Restore(context.Background(), dest, id, t.TempDir(), nil, nil, "", restic.RestoreOptions{Verify: true})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if sum.TotalFiles < uint64(len(want)) || sum.BytesRestored == 0 {
		t.Errorf("summary = %+v, want at least %d files and some bytes", sum, len(want))
	}
}

// TestPreviewRestore_InPlace damages the source, then previews an in-place
// restore with --overwrite if-changed --delete --verify (restic refuses
// --verify with --dry-run, so the preview must leave it out): the damaged
// file is updated, the extra file deleted, the rest unchanged, and nothing is
// written.
func TestPreviewRestore_InPlace(t *testing.T) {
	w, dest, src, id, _ := backedUp(t)
	restictest.DamageTree(t, src)
	before := restictest.Capture(t, src)

	opts := restic.RestoreOptions{Overwrite: "if-changed", Delete: true, Verify: true}
	p, err := w.PreviewRestore(context.Background(), dest, id, "/", []string{src}, nil, "", opts, 50)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if p.Files["deleted"] != 1 {
		t.Errorf("deleted files = %d, want 1 (extra.txt): %+v", p.Files["deleted"], p.Items)
	}
	if p.Files["updated"]+p.Files["restored"] == 0 {
		t.Errorf("no file would be written back: %+v", p.Files)
	}
	if p.Files["unchanged"] == 0 {
		t.Errorf("no file is unchanged: %+v", p.Files)
	}
	for _, it := range p.Items {
		if !strings.HasPrefix(it.Path, src+"/") {
			t.Errorf("item %q is outside the restored folder %q", it.Path, src)
		}
	}
	if p.Summary.TotalFiles == 0 {
		t.Errorf("summary = %+v, want counts", p.Summary)
	}
	after := restictest.Capture(t, src)
	if len(after) != len(before) {
		t.Errorf("the dry run changed the source: %d entries before, %d after", len(before), len(after))
	}
}

func TestPreviewRestore_ToNewFolder(t *testing.T) {
	w, dest, _, id, want := backedUp(t)
	target := filepath.Join(t.TempDir(), "not-created")
	p, err := w.PreviewRestore(context.Background(), dest, id, target, nil, nil, "", restic.RestoreOptions{}, 2)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	files := 0
	for _, e := range want {
		if e.Type == "file" {
			files++
		}
	}
	if got := p.Files["restored"]; got < uint64(files) {
		t.Errorf("restored files = %d, want at least the %d fixture files", got, files)
	}
	if len(p.Items) != 2 || !p.Truncated {
		t.Errorf("items = %d (truncated %v), want 2 and truncated", len(p.Items), p.Truncated)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the dry run created the target folder: %v", err)
	}
}

func TestPreviewRestore_MatchesNothing(t *testing.T) {
	w, dest, src, id, _ := backedUp(t)
	p, err := w.PreviewRestore(context.Background(), dest, id, t.TempDir(), []string{src + "/does-not-exist"}, nil, "", restic.RestoreOptions{}, 50)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(p.Items) != 0 || p.Summary.TotalFiles != 0 {
		t.Errorf("preview = %+v, want nothing", p)
	}
}

func TestLs_ListsBackedUpEntries(t *testing.T) {
	w, dest, src, id, want := backedUp(t)
	entries, err := w.Ls(context.Background(), dest, id, src)
	if err != nil {
		t.Fatalf("ls: %v", err)
	}
	var got, exp []string
	for _, e := range entries {
		got = append(got, filepath.Base(e.Path))
	}
	for p := range want {
		if !strings.Contains(p, "/") {
			exp = append(exp, p)
		}
	}
	sort.Strings(got)
	sort.Strings(exp)
	if strings.Join(got, "\x00") != strings.Join(exp, "\x00") {
		t.Fatalf("ls entries = %q, want %q", got, exp)
	}
}

func TestDump_File(t *testing.T) {
	w, dest, src, id, want := backedUp(t)
	var buf bytes.Buffer
	if err := w.Dump(context.Background(), dest, id, src+"/nested/deep/er/file.bin", false, &buf); err != nil {
		t.Fatalf("dump: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	if got := hex.EncodeToString(sum[:]); got != want["nested/deep/er/file.bin"].SHA256 {
		t.Fatalf("dumped sha256 = %s, want %s", got, want["nested/deep/er/file.bin"].SHA256)
	}
}

func TestDump_DirArchive(t *testing.T) {
	w, dest, src, id, _ := backedUp(t)
	var buf bytes.Buffer
	if err := w.Dump(context.Background(), dest, id, src+"/private-dir", true, &buf); err != nil {
		t.Fatalf("dump: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	var names []string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		names = append(names, f.Name)
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		if string(data) != "inside\n" {
			t.Errorf("%s = %q, want %q", f.Name, data, "inside\n")
		}
	}
	if len(names) != 1 || filepath.Base(names[0]) != "inside.txt" || !strings.Contains(names[0], "private-dir") {
		t.Fatalf("zip file entries = %q, want exactly private-dir/inside.txt", names)
	}
}
