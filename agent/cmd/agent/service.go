package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/arkeep-io/arkeep/agent/internal/envfile"
)

// This file holds the part of the Windows service support that has nothing
// Windows-specific in it: the `service` command line, the layout of the data
// directory and the configuration file the installer writes. It builds on
// every platform so that it is tested everywhere; only service_windows.go
// talks to the service manager.

const (
	serviceName        = "ArkeepAgent"
	serviceDisplayName = "Arkeep Backup Agent"
	serviceDescription = "Runs the backups and restores that an Arkeep server assigns to this machine."

	// How long `service start` and `service stop` wait for the new state by
	// default. A stop is slow when a restic run has to be cancelled: the
	// agent gives it up to 30 seconds.
	defaultStartWait = 30 * time.Second
	defaultStopWait  = 90 * time.Second
)

// dataLayout is where a Windows installation keeps what is not the binary.
type dataLayout struct {
	Dir      string // %ProgramData%\Arkeep: the only place restricted to SYSTEM and Administrators
	EnvFile  string // agent.env, the configuration file
	StateDir string // agent key, certificates, extracted restic and rclone, restic cache
	LogsDir  string
	LogFile  string // agent.log, rotated by size
	CrashLog string // what the Go runtime prints when the agent dies
}

// newDataLayout lays the data directory out under programData, the machine's
// %ProgramData% folder.
func newDataLayout(programData string) dataLayout {
	dir := filepath.Join(programData, "Arkeep")
	logs := filepath.Join(dir, "logs")
	return dataLayout{
		Dir:      dir,
		EnvFile:  filepath.Join(dir, "agent.env"),
		StateDir: filepath.Join(dir, "state"),
		LogsDir:  logs,
		LogFile:  filepath.Join(logs, "agent.log"),
		CrashLog: filepath.Join(logs, "agent-crash.log"),
	}
}

// serviceSetting links a setting the installer can write to the configuration
// file to the flag and the environment variable that carry it. Only settings
// that make sense on a Windows host are listed.
type serviceSetting struct {
	flag string
	env  string
	path bool // a file or directory: made absolute, because the service starts in System32
}

var serviceSettings = []serviceSetting{
	{flag: "server-addr", env: "ARKEEP_SERVER_ADDR"},
	{flag: "agent-secret", env: "ARKEEP_AGENT_SECRET"},
	{flag: "server-http-addr", env: "ARKEEP_SERVER_HTTP_ADDR"},
	{flag: "grpc-tls-ca", env: "ARKEEP_GRPC_TLS_CA", path: true},
	{flag: "grpc-insecure", env: "ARKEEP_GRPC_INSECURE"},
	{flag: "hostname", env: "ARKEEP_AGENT_HOSTNAME"},
	{flag: "log-level", env: "ARKEEP_LOG_LEVEL"},
	{flag: "log-file", env: "ARKEEP_LOG_FILE", path: true},
	{flag: "state-dir", env: "ARKEEP_STATE_DIR", path: true},
}

// settingsToInstall returns what `service install` writes to the
// configuration file: each setting given as a flag, or else as an environment
// variable (which keeps the secret off the command line). A setting given
// neither way keeps the agent's default.
func settingsToInstall(cmd *cobra.Command) ([]envfile.Entry, error) {
	var entries []envfile.Entry
	for _, s := range serviceSettings {
		var value string
		if f := cmd.Flags().Lookup(s.flag); f != nil && f.Changed {
			value = f.Value.String()
		} else {
			value = os.Getenv(s.env)
		}
		if value == "" {
			continue
		}
		if s.path {
			abs, err := filepath.Abs(value)
			if err != nil {
				return nil, fmt.Errorf("--%s: %w", s.flag, err)
			}
			value = abs
		}
		entries = append(entries, envfile.Entry{Name: s.env, Value: value})
	}
	return entries, nil
}

// configHeader opens the configuration file the installer writes.
const configHeader = `Arkeep agent configuration, read by the arkeep-agent Windows service.

This file holds the agent secret. It sits in a directory that only SYSTEM and
Administrators can read: keep it that way.

Restart the service after a change: arkeep-agent service stop, then start.
Variables set in the machine's environment win over this file, and command
line flags win over both. Every ARKEEP_* setting of the agent can go here:
see https://arkeep.io/docs/reference/agent-config/`

// buildConfigFile renders the configuration file for entries, with a
// placeholder for each required setting that is missing.
func buildConfigFile(entries []envfile.Entry) ([]byte, error) {
	data, err := envfile.Render(configHeader, entries)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, e := range entries {
		have[e.Name] = true
	}
	var b strings.Builder
	b.Write(data)
	for _, req := range []struct{ env, hint string }{
		{"ARKEEP_SERVER_ADDR", "Required: host:port of the server's gRPC endpoint, without a scheme."},
		{"ARKEEP_AGENT_SECRET", "Required: the shared secret set as ARKEEP_AGENT_SECRET on the server."},
	} {
		if !have[req.env] {
			fmt.Fprintf(&b, "\n# %s\n#%s=\n", req.hint, req.env)
		}
	}
	return []byte(b.String()), nil
}

// installRequest is what `service install` asks the platform to do.
type installRequest struct {
	// Settings to write to the configuration file. Empty keeps an existing
	// file as it is, and creates a template when there is none.
	Settings []envfile.Entry
	// OverwriteConfig allows Settings to replace an existing file.
	OverwriteConfig bool
}

// installResult describes what an install did.
type installResult struct {
	Executable    string
	ConfigFile    string
	ConfigWritten bool // false: an existing file was kept
	LogFile       string
	NeedsConfig   bool // the file still lacks the server address or the secret
	Warnings      []string
}

// serviceStatus is the state of the installed service.
type serviceStatus struct {
	Installed bool
	Running   bool
	State     string // "running", "stopped", "start pending", ...
}

// serviceManager is the platform's service control: the Windows service
// manager, or a fake in the tests.
type serviceManager interface {
	Install(installRequest) (installResult, error)
	Uninstall(purge bool) error
	Start(wait time.Duration) error
	Stop(wait time.Duration) error
	Status() (serviceStatus, error)
}

// sayTo returns a printf-style function that writes a line to the command's
// standard output.
func sayTo(cmd *cobra.Command) func(format string, args ...any) {
	out := cmd.OutOrStdout()
	return func(format string, args ...any) { _, _ = fmt.Fprintf(out, format+"\n", args...) }
}

// newServiceCmd builds `arkeep-agent service`. It uses the root command's
// persistent flags (--server-addr, --agent-secret and the others) as the
// settings to install.
func newServiceCmd(m serviceManager) *cobra.Command {
	svcCmd := &cobra.Command{
		Use:   "service",
		Short: "Install and control the agent as a Windows service",
		Long: `Install, remove and control the agent as a Windows service named ` + serviceName + `.

The service runs as LocalSystem, starts automatically (delayed) at boot and
restarts itself after a failure. Its configuration is the file
%ProgramData%\Arkeep\agent.env and its log is %ProgramData%\Arkeep\logs\agent.log.
Run install, uninstall, start and stop from an elevated prompt.`,
		// Without these, cobra prints the help for an unknown subcommand and
		// exits 0.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}

	var overwrite bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Install the service and write its configuration",
		Long: `Install the service for this executable and create %ProgramData%\Arkeep, restricted
to SYSTEM and Administrators, with the configuration file in it.

Settings given as flags or ARKEEP_* environment variables are written to
agent.env, for example:

  arkeep-agent service install --server-addr backup.example.com:9090

Pass the secret in ARKEEP_AGENT_SECRET to keep it off the command line. An
existing agent.env is kept unless --overwrite-config is given. The executable
is registered where it is: install it first in a directory only administrators
can write, such as C:\Program Files\Arkeep.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, err := settingsToInstall(cmd)
			if err != nil {
				return err
			}
			res, err := m.Install(installRequest{Settings: settings, OverwriteConfig: overwrite})
			if err != nil {
				return err
			}
			say := sayTo(cmd)
			for _, w := range res.Warnings {
				say("Warning: %s", w)
			}
			say("Installed the %s service for %s", serviceName, res.Executable)
			if res.ConfigWritten {
				say("Wrote the configuration to %s", res.ConfigFile)
			} else {
				say("Kept the existing configuration in %s", res.ConfigFile)
			}
			say("The log is %s", res.LogFile)
			if res.NeedsConfig {
				say("Set ARKEEP_SERVER_ADDR and ARKEEP_AGENT_SECRET in %s, then run: arkeep-agent service start", res.ConfigFile)
			} else {
				say("Start it with: arkeep-agent service start")
			}
			return nil
		},
	}
	install.Flags().BoolVar(&overwrite, "overwrite-config", false, "Replace an existing agent.env with the settings given")

	var purge bool
	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop and remove the service",
		Long: `Stop the service if it runs, then remove it. The data directory (configuration,
agent key, enrollment and logs) stays, so installing again brings back the same
agent. --purge deletes it too: the agent then enrolls as a new one.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := m.Uninstall(purge); err != nil {
				return err
			}
			sayTo(cmd)("Removed the %s service", serviceName)
			return nil
		},
	}
	uninstall.Flags().BoolVar(&purge, "purge", false, "Also delete %ProgramData%\\Arkeep, including the agent's identity")

	var startWait time.Duration
	start := &cobra.Command{
		Use:   "start",
		Short: "Start the service and wait until it runs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := m.Start(startWait); err != nil {
				return err
			}
			sayTo(cmd)("%s is running", serviceName)
			return nil
		},
	}
	start.Flags().DurationVar(&startWait, "wait", defaultStartWait, "How long to wait for the service to run")

	var stopWait time.Duration
	stop := &cobra.Command{
		Use:   "stop",
		Short: "Stop the service and wait until it has stopped",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := m.Stop(stopWait); err != nil {
				return err
			}
			sayTo(cmd)("%s is stopped", serviceName)
			return nil
		},
	}
	stop.Flags().DurationVar(&stopWait, "wait", defaultStopWait, "How long to wait for the service to stop")

	status := &cobra.Command{
		Use:   "status",
		Short: "Print the state of the service",
		Long: `Print the state of the service. The exit status is 0 only when it is running,
so scripts can test it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := m.Status()
			if err != nil {
				return err
			}
			if !st.Installed {
				return fmt.Errorf("the %s service is not installed", serviceName)
			}
			sayTo(cmd)("%s: %s", serviceName, st.State)
			if !st.Running {
				return fmt.Errorf("the %s service is not running", serviceName)
			}
			return nil
		},
	}

	svcCmd.AddCommand(install, uninstall, start, stop, status)
	return svcCmd
}
