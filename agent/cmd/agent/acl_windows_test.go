//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/envfile"
)

func TestRestrictedDirHasOnlySystemAndAdministrators(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := createRestrictedDir(dir); err != nil {
		t.Fatalf("createRestrictedDir() error = %v", err)
	}
	if err := checkRestricted(dir, true); err != nil {
		t.Errorf("checkRestricted(dir) error = %v", err)
	}

	// What is created inside inherits the restriction.
	sub := filepath.Join(dir, "state")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "agent.env")
	if err := os.WriteFile(file, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{sub, file} {
		if err := checkRestricted(p, false); err != nil {
			t.Errorf("checkRestricted(%s) error = %v", p, err)
		}
	}
	if err := checkOwner(dir); err != nil {
		t.Errorf("checkOwner() error = %v", err)
	}
}

func TestRestrictDirTightensAnOpenDirectory(t *testing.T) {
	// A directory under the temp folder inherits access for the user and,
	// on a runner, for more than SYSTEM and Administrators.
	dir := filepath.Join(t.TempDir(), "open")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "key")
	if err := os.WriteFile(file, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if checkRestricted(dir, true) == nil {
		t.Fatal("a directory that inherits its permissions passed the check")
	}
	if err := restrictDir(dir); err != nil {
		t.Fatalf("restrictDir() error = %v", err)
	}
	if err := checkRestricted(dir, true); err != nil {
		t.Errorf("directory after restrictDir: %v", err)
	}
	if err := checkRestricted(file, false); err != nil {
		t.Errorf("file inside after restrictDir: %v", err)
	}
}

func TestCheckRestrictedNamesWhoHasAccess(t *testing.T) {
	dir := t.TempDir()
	err := checkRestricted(dir, false)
	if err == nil {
		t.Skip("the temp folder is already private on this machine")
	}
	if !strings.Contains(err.Error(), "grants access to") {
		t.Errorf("error = %q, want it to name an account", err)
	}
}

func TestCheckNotRedirectedRefusesJunction(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := checkNotRedirected(target); err != nil {
		t.Errorf("a plain directory: %v", err)
	}
	link := filepath.Join(base, "link")
	if out, err := exec.Command("cmd", "/C", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create a junction: %v: %s", err, out)
	}
	if err := checkNotRedirected(link); err == nil {
		t.Error("a junction passed the check")
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkNotRedirected(file); err == nil {
		t.Error("a file passed as a directory")
	}
}

func TestUnderUserFolder(t *testing.T) {
	for path, want := range map[string]bool{
		`C:\Users\someone\Downloads\arkeep-agent.exe`: true,
		`c:\users\someone\arkeep-agent.exe`:           true,
		`C:\Program Files\Arkeep\arkeep-agent.exe`:    false,
		`D:\Tools\arkeep-agent.exe`:                   false,
		`C:\UsersTools\arkeep-agent.exe`:              false,
	} {
		if got := underUserFolder(path); got != want {
			t.Errorf("underUserFolder(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestMissingRequired(t *testing.T) {
	if !missingRequired(nil) {
		t.Error("an empty configuration is complete")
	}
	if missingRequired(parseEntries(t, "ARKEEP_SERVER_ADDR=h:9090\nARKEEP_AGENT_SECRET=x\n")) {
		t.Error("a complete configuration is incomplete")
	}
	if !missingRequired(parseEntries(t, "ARKEEP_SERVER_ADDR=h:9090\nARKEEP_AGENT_SECRET=\n")) {
		t.Error("an empty secret counts as set")
	}
}

func parseEntries(t *testing.T, content string) []envfile.Entry {
	t.Helper()
	entries, err := envfile.Parse(strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	return entries
}
