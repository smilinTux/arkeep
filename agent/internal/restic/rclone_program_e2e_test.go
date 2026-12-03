//go:build !windows

package restic_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
)

// The real restic must run the rclone program the agent names, even when its
// path holds characters restic's option parsing treats specially (a space
// here; a backslash on Windows). The fake rclone only leaves a marker and
// fails, so the init fails after restic has started it.
func TestRcloneProgram_RealResticRunsThePath(t *testing.T) {
	resticBin, err := restic.NewExtractor(t.TempDir()).ResticPath()
	if err != nil {
		t.Fatalf("extract restic: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "rclone dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "ran")
	fake := filepath.Join(dir, "fake rclone")
	script := "#!/bin/sh\ntouch '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	w := restic.NewWrapperWithBinaries(resticBin, fake, zap.NewNop())
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dest := restic.Destination{Type: restic.DestRclone, RepoURL: "rclone:remote:repo", Password: "test-password"}
	if err := w.Init(ctx, dest); err == nil {
		t.Fatal("init through the failing fake rclone succeeded")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("restic did not run the rclone program at %q: %v", fake, err)
	}
}
