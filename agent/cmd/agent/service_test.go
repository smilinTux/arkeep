package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/arkeep-io/arkeep/agent/internal/envfile"
)

// fakeManager records what the commands ask of the service manager.
type fakeManager struct {
	installed   []installRequest
	installRes  installResult
	installErr  error
	uninstalled []bool
	started     []time.Duration
	stopped     []time.Duration
	status      serviceStatus
	err         error
}

func (f *fakeManager) Install(r installRequest) (installResult, error) {
	f.installed = append(f.installed, r)
	return f.installRes, f.installErr
}
func (f *fakeManager) Uninstall(purge bool) error {
	f.uninstalled = append(f.uninstalled, purge)
	return f.err
}
func (f *fakeManager) Start(wait time.Duration) error {
	f.started = append(f.started, wait)
	return f.err
}
func (f *fakeManager) Stop(wait time.Duration) error {
	f.stopped = append(f.stopped, wait)
	return f.err
}
func (f *fakeManager) Status() (serviceStatus, error) { return f.status, f.err }

// unsetEnv removes names from the environment for the test and restores them
// afterwards.
func unsetEnv(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		t.Setenv(n, "")
		if err := os.Unsetenv(n); err != nil {
			t.Fatal(err)
		}
	}
}

func clearServiceEnv(t *testing.T) {
	t.Helper()
	for _, s := range serviceSettings {
		unsetEnv(t, s.env)
	}
}

// runService runs `arkeep-agent <args>` against a root command whose service
// command drives m, and returns what it printed.
func runService(t *testing.T, m serviceManager, args ...string) (string, error) {
	t.Helper()
	root := newRootCmd()
	for _, c := range root.Commands() {
		if c.Name() == "service" { // the real one, on Windows
			root.RemoveCommand(c)
		}
	}
	root.AddCommand(newServiceCmd(m))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestInstallWritesFlagsAndEnvironmentSettings(t *testing.T) {
	clearServiceEnv(t)
	const secret = "s3cr3t-not-for-output"
	t.Setenv("ARKEEP_AGENT_SECRET", secret)
	t.Setenv("ARKEEP_LOG_LEVEL", "debug")
	dir := t.TempDir()

	fm := &fakeManager{installRes: installResult{Executable: "arkeep-agent.exe", ConfigFile: "agent.env", ConfigWritten: true, LogFile: "agent.log"}}
	out, err := runService(t, fm, "service", "install",
		"--server-addr", "backup.example.com:9090",
		"--grpc-tls-ca", filepath.Join(dir, "ca.crt"),
		"--log-level", "warn", // a flag beats the environment
		"--grpc-insecure")
	if err != nil {
		t.Fatalf("install error = %v\n%s", err, out)
	}
	if len(fm.installed) != 1 {
		t.Fatalf("Install called %d times", len(fm.installed))
	}
	want := []envfile.Entry{
		{Name: "ARKEEP_SERVER_ADDR", Value: "backup.example.com:9090"},
		{Name: "ARKEEP_AGENT_SECRET", Value: secret},
		{Name: "ARKEEP_GRPC_TLS_CA", Value: filepath.Join(dir, "ca.crt")},
		{Name: "ARKEEP_GRPC_INSECURE", Value: "true"},
		{Name: "ARKEEP_LOG_LEVEL", Value: "warn"},
	}
	if got := fm.installed[0].Settings; !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %#v, want %#v", got, want)
	}
	if fm.installed[0].OverwriteConfig {
		t.Error("OverwriteConfig set without the flag")
	}
	if strings.Contains(out, secret) {
		t.Errorf("output prints the secret:\n%s", out)
	}
	for _, want := range []string{"Installed the ArkeepAgent service", "Wrote the configuration to agent.env", "arkeep-agent service start"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestInstallMakesPathsAbsolute(t *testing.T) {
	clearServiceEnv(t)
	fm := &fakeManager{}
	if _, err := runService(t, fm, "service", "install", "--grpc-tls-ca", "ca.crt", "--state-dir", "state"); err != nil {
		t.Fatal(err)
	}
	for _, e := range fm.installed[0].Settings {
		if !filepath.IsAbs(e.Value) {
			t.Errorf("%s = %q, want an absolute path: the service starts in another directory", e.Name, e.Value)
		}
	}
}

func TestInstallWithoutSettingsKeepsDefaults(t *testing.T) {
	clearServiceEnv(t)
	fm := &fakeManager{installRes: installResult{ConfigFile: "agent.env", NeedsConfig: true}}
	out, err := runService(t, fm, "service", "install", "--overwrite-config")
	if err != nil {
		t.Fatal(err)
	}
	if len(fm.installed[0].Settings) != 0 || !fm.installed[0].OverwriteConfig {
		t.Errorf("request = %#v", fm.installed[0])
	}
	if !strings.Contains(out, "Set ARKEEP_SERVER_ADDR and ARKEEP_AGENT_SECRET in agent.env") {
		t.Errorf("output does not tell what is missing:\n%s", out)
	}
}

func TestInstallPrintsWarningsAndKeptConfig(t *testing.T) {
	clearServiceEnv(t)
	fm := &fakeManager{installRes: installResult{ConfigFile: "agent.env", Warnings: []string{"move it"}}}
	out, err := runService(t, fm, "service", "install")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Warning: move it", "Kept the existing configuration in agent.env"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestInstallErrorIsReturned(t *testing.T) {
	clearServiceEnv(t)
	fm := &fakeManager{installErr: errors.New("cannot restrict the folder")}
	if _, err := runService(t, fm, "service", "install"); err == nil || !strings.Contains(err.Error(), "cannot restrict") {
		t.Errorf("error = %v", err)
	}
}

func TestServiceCommandArguments(t *testing.T) {
	clearServiceEnv(t)
	fm := &fakeManager{}
	for _, args := range [][]string{
		{"service", "install", "extra"},
		{"service", "uninstall", "extra"},
		{"service", "start", "extra"},
		{"service", "stop", "extra"},
		{"service", "status", "extra"},
		{"service", "start", "--wait", "soon"},
		{"service", "frobnicate"},
	} {
		if _, err := runService(t, fm, args...); err == nil {
			t.Errorf("%v succeeded, want an error", args)
		}
	}
	if len(fm.installed)+len(fm.uninstalled)+len(fm.started)+len(fm.stopped) != 0 {
		t.Error("a rejected command reached the service manager")
	}
}

func TestStartStopUninstallPassTheirOptions(t *testing.T) {
	clearServiceEnv(t)
	fm := &fakeManager{}
	if _, err := runService(t, fm, "service", "start"); err != nil {
		t.Fatal(err)
	}
	if _, err := runService(t, fm, "service", "start", "--wait", "5s"); err != nil {
		t.Fatal(err)
	}
	if _, err := runService(t, fm, "service", "stop"); err != nil {
		t.Fatal(err)
	}
	if _, err := runService(t, fm, "service", "stop", "--wait", "7s"); err != nil {
		t.Fatal(err)
	}
	if _, err := runService(t, fm, "service", "uninstall"); err != nil {
		t.Fatal(err)
	}
	if _, err := runService(t, fm, "service", "uninstall", "--purge"); err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{defaultStartWait, 5 * time.Second}; !reflect.DeepEqual(fm.started, want) {
		t.Errorf("start waits = %v, want %v", fm.started, want)
	}
	if want := []time.Duration{defaultStopWait, 7 * time.Second}; !reflect.DeepEqual(fm.stopped, want) {
		t.Errorf("stop waits = %v, want %v", fm.stopped, want)
	}
	if want := []bool{false, true}; !reflect.DeepEqual(fm.uninstalled, want) {
		t.Errorf("purge = %v, want %v", fm.uninstalled, want)
	}
}

func TestStatusExitsZeroOnlyWhenRunning(t *testing.T) {
	tests := []struct {
		name    string
		status  serviceStatus
		wantErr string
		wantOut string
	}{
		{"running", serviceStatus{Installed: true, Running: true, State: "running"}, "", "ArkeepAgent: running"},
		{"stopped", serviceStatus{Installed: true, State: "stopped"}, "not running", "ArkeepAgent: stopped"},
		{"not installed", serviceStatus{}, "not installed", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runService(t, &fakeManager{status: tt.status}, "service", "status")
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("error = %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
			}
			if tt.wantOut != "" && !strings.Contains(out, tt.wantOut) {
				t.Errorf("output = %q, want %q", out, tt.wantOut)
			}
		})
	}
}

func TestBuildConfigFile(t *testing.T) {
	t.Run("placeholders for what is missing", func(t *testing.T) {
		data, err := buildConfigFile([]envfile.Entry{{Name: "ARKEEP_SERVER_ADDR", Value: "h:9090"}})
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, "\nARKEEP_SERVER_ADDR=h:9090\n") {
			t.Errorf("server address missing:\n%s", text)
		}
		if !strings.Contains(text, "\n#ARKEEP_AGENT_SECRET=\n") || strings.Contains(text, "\n#ARKEEP_SERVER_ADDR=") {
			t.Errorf("placeholders wrong:\n%s", text)
		}
		got, err := envfile.Parse(bytes.NewReader(data))
		if err != nil || !reflect.DeepEqual(got, []envfile.Entry{{Name: "ARKEEP_SERVER_ADDR", Value: "h:9090"}}) {
			t.Errorf("Parse() = %v, %v", got, err)
		}
	})
	t.Run("nothing missing", func(t *testing.T) {
		data, err := buildConfigFile([]envfile.Entry{
			{Name: "ARKEEP_SERVER_ADDR", Value: "h:9090"},
			{Name: "ARKEEP_AGENT_SECRET", Value: "x"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "#ARKEEP_") {
			t.Errorf("placeholder written for a setting that is there:\n%s", data)
		}
	})
	t.Run("a bad value is an error", func(t *testing.T) {
		if _, err := buildConfigFile([]envfile.Entry{{Name: "ARKEEP_SERVER_ADDR", Value: "a\nb"}}); err == nil {
			t.Error("a value with a line break was accepted")
		}
	})
}

func TestNewDataLayout(t *testing.T) {
	l := newDataLayout(filepath.Join("C:", "ProgramData"))
	for name, got := range map[string]string{
		"dir":   l.Dir,
		"env":   l.EnvFile,
		"state": l.StateDir,
		"logs":  l.LogsDir,
		"log":   l.LogFile,
		"crash": l.CrashLog,
	} {
		if !strings.HasPrefix(got, filepath.Join("C:", "ProgramData", "Arkeep")) {
			t.Errorf("%s = %q is outside the Arkeep folder", name, got)
		}
	}
	if filepath.Base(l.EnvFile) != "agent.env" || filepath.Base(l.LogFile) != "agent.log" ||
		filepath.Dir(l.LogFile) != l.LogsDir || filepath.Dir(l.StateDir) != l.Dir {
		t.Errorf("layout = %+v", l)
	}
}

func TestServiceCommandIsRegisteredOnlyOnWindows(t *testing.T) {
	root := newRootCmd()
	var found *cobra.Command
	for _, c := range root.Commands() {
		if c.Name() == "service" {
			found = c
		}
	}
	if (found != nil) != isWindowsBuild {
		t.Errorf("service command registered = %v, want %v", found != nil, isWindowsBuild)
	}
}
