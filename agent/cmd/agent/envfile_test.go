package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func serverAddrFlag(t *testing.T, args ...string) string {
	t.Helper()
	root := newRootCmd()
	if err := root.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	return root.PersistentFlags().Lookup("server-addr").Value.String()
}

// The order of precedence is flag, then environment, then configuration file,
// then default.
func TestConfigurationFilePrecedence(t *testing.T) {
	unsetEnv(t, "ARKEEP_SERVER_ADDR", "ARKEEP_LOG_LEVEL")
	t.Setenv("ARKEEP_ENV_FILE", writeEnvFile(t, "ARKEEP_SERVER_ADDR=file.example.com:9090\nARKEEP_LOG_LEVEL=debug\n"))

	// The file is read before the flags are defined, so their defaults see it.
	if err := loadEnvFile(nil); err != nil {
		t.Fatalf("loadEnvFile() error = %v", err)
	}
	if got := serverAddrFlag(t); got != "file.example.com:9090" {
		t.Errorf("server-addr = %q, want the file's", got)
	}
	if got := serverAddrFlag(t, "--server-addr", "flag.example.com:9090"); got != "flag.example.com:9090" {
		t.Errorf("server-addr with a flag = %q, want the flag's", got)
	}
}

func TestConfigurationFileLosesToEnvironment(t *testing.T) {
	unsetEnv(t, "ARKEEP_LOG_LEVEL")
	t.Setenv("ARKEEP_SERVER_ADDR", "env.example.com:9090")
	t.Setenv("ARKEEP_ENV_FILE", writeEnvFile(t, "ARKEEP_SERVER_ADDR=file.example.com:9090\nARKEEP_LOG_LEVEL=debug\n"))
	if err := loadEnvFile(nil); err != nil {
		t.Fatal(err)
	}
	if got := serverAddrFlag(t); got != "env.example.com:9090" {
		t.Errorf("server-addr = %q, want the environment's", got)
	}
	if got := os.Getenv("ARKEEP_LOG_LEVEL"); got != "debug" {
		t.Errorf("ARKEEP_LOG_LEVEL = %q, want the file's: the environment did not set it", got)
	}
}

func TestExplicitConfigurationFileMustExist(t *testing.T) {
	t.Setenv("ARKEEP_ENV_FILE", filepath.Join(t.TempDir(), "absent.env"))
	if err := loadEnvFile(nil); err == nil {
		t.Error("loadEnvFile() accepted a missing explicit file")
	}
}

func TestBrokenConfigurationFileStopsOnlyTheAgent(t *testing.T) {
	path := writeEnvFile(t, "this is not a setting\n")
	t.Setenv("ARKEEP_ENV_FILE", path)

	err := loadEnvFile(nil)
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("loadEnvFile() error = %v, want one naming the file", err)
	}
	// The commands that repair or inspect the installation do not read it.
	for _, args := range [][]string{{"service", "status"}, {"version"}, {"help"}} {
		if err := loadEnvFile(args); err != nil {
			t.Errorf("loadEnvFile(%v) error = %v", args, err)
		}
	}
	// Through execute, the broken file fails the run but not `version`.
	if err := execute(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "read configuration file") {
		t.Errorf("execute() error = %v, want the configuration file error", err)
	}
	if err := execute(context.Background(), []string{"version"}); err != nil {
		t.Errorf("execute(version) error = %v", err)
	}
}

func TestNoConfigurationFileByDefaultOffWindows(t *testing.T) {
	unsetEnv(t, "ARKEEP_ENV_FILE")
	path, explicit := envFilePath()
	if explicit {
		t.Error("a file is explicit without ARKEEP_ENV_FILE")
	}
	if path != defaultEnvFile() {
		t.Errorf("envFilePath() = %q, want the default %q", path, defaultEnvFile())
	}
}
