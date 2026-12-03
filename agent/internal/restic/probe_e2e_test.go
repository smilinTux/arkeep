package restic_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
	"github.com/arkeep-io/arkeep/shared/probe"
)

func TestProbe_LocalRepository(t *testing.T) {
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)

	r := w.Probe(context.Background(), dest)
	if r.Backend != "local" {
		t.Errorf("backend = %q, want local", r.Backend)
	}
	for name, c := range map[string]probe.Check{
		"reachable": r.Reachable, "list": r.List, "read": r.Read, "write": r.Write, "delete": r.Delete,
	} {
		if c.Status != probe.Allowed {
			t.Errorf("%s = %+v, want allowed", name, c)
		}
	}
	if len(r.LeftBehind) != 0 {
		t.Errorf("left behind: %v", r.LeftBehind)
	}
	if r.FreeBytes == nil || *r.FreeBytes <= 0 {
		t.Errorf("free bytes not reported: %v", r.FreeBytes)
	}
	if _, err := os.Stat(filepath.Join(dest.RepoURL, probe.Dir)); !os.IsNotExist(err) {
		t.Errorf("the probe directory is still there: %v", err)
	}
	// The repository is untouched and still opens.
	if _, err := w.Snapshots(context.Background(), dest); err != nil {
		t.Errorf("repository unusable after the probe: %v", err)
	}
}

func TestProbe_LocalPathWithoutRepository(t *testing.T) {
	w := restictest.Wrapper(t)
	dest := restictest.NewLocalRepo(t) // the path does not exist yet

	r := w.Probe(context.Background(), dest)
	if r.Reachable.Status != probe.Allowed || r.List.Status != probe.Skipped || r.Read.Status != probe.Skipped {
		t.Errorf("reachable/list/read = %s/%s/%s, want allowed/skipped/skipped", r.Reachable.Status, r.List.Status, r.Read.Status)
	}
	if r.Write.Status != probe.Allowed || r.Delete.Status != probe.Allowed {
		t.Errorf("write/delete = %+v/%+v, want allowed", r.Write, r.Delete)
	}
}

func TestProbe_ReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	if err := os.Chmod(dest.RepoURL, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dest.RepoURL, 0o755) })

	r := w.Probe(context.Background(), restic.Destination{Type: dest.Type, RepoURL: dest.RepoURL})
	if r.List.Status != probe.Allowed || r.Read.Status != probe.Allowed {
		t.Errorf("list/read = %+v/%+v, want allowed", r.List, r.Read)
	}
	if r.Write.Status != probe.Denied {
		t.Errorf("write = %+v, want denied", r.Write)
	}
	if r.Delete.Status != probe.Skipped {
		t.Errorf("delete = %+v, want skipped", r.Delete)
	}
}
