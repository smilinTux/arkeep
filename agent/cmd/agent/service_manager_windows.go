//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/arkeep-io/arkeep/agent/internal/envfile"
)

// errNotInstalled is what openService returns when the service does not exist.
var errNotInstalled = fmt.Errorf("the %s service is not installed", serviceName)

// windowsManager is the serviceManager over the Windows service control
// manager.
type windowsManager struct{}

// settleTime is how long `service start` watches a service that reports
// running before it believes it: an agent that cannot read its configuration or
// create its log file ends within seconds.
const settleTime = 3 * time.Second

func (windowsManager) Install(req installRequest) (installResult, error) {
	l := layout()
	res := installResult{ConfigFile: l.EnvFile, LogFile: l.LogFile}
	if err := requireElevated(); err != nil {
		return res, err
	}
	exe, err := os.Executable()
	if err != nil {
		return res, fmt.Errorf("find this executable: %w", err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return res, fmt.Errorf("find this executable: %w", err)
	}
	if exe, err = filepath.Abs(exe); err != nil {
		return res, fmt.Errorf("find this executable: %w", err)
	}
	res.Executable = exe
	if underUserFolder(exe) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s is in a user's folder: that user could replace it with a program that then runs as SYSTEM. Move it to a folder only administrators can write, such as %s, and install again.", exe, filepath.Join(os.Getenv("ProgramFiles"), "Arkeep")))
	}

	m, err := mgr.Connect()
	if err != nil {
		return res, fmt.Errorf("connect to the service manager: %w", err)
	}
	defer func() { _ = m.Disconnect() }()
	if s, err := m.OpenService(serviceName); err == nil {
		_ = s.Close()
		return res, fmt.Errorf("the %s service is already installed: run `arkeep-agent service uninstall` first", serviceName)
	}

	// The data directory comes first: nothing is registered if it cannot be
	// made private.
	if err := prepareDataDir(l); err != nil {
		return res, fmt.Errorf("prepare %s: %w", l.Dir, err)
	}
	res.ConfigWritten, res.NeedsConfig, err = writeConfig(l, req)
	if err != nil {
		return res, err
	}

	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName:      serviceDisplayName,
		Description:      serviceDescription,
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true,
		ErrorControl:     mgr.ErrorNormal,
		// ServiceStartName stays empty: LocalSystem.
	})
	if err != nil {
		return res, fmt.Errorf("create the service: %w", err)
	}
	defer func() { _ = s.Close() }()
	undo := func(err error) (installResult, error) {
		_ = s.Delete()
		return res, err
	}

	// Restart on a crash and on an exit with an error, with growing delays; the
	// last delay repeats for every later failure. The counter resets after a
	// day without one.
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: time.Minute},
	}, 24*60*60); err != nil {
		return undo(fmt.Errorf("set the recovery actions: %w", err))
	}
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return undo(fmt.Errorf("set the recovery actions: %w", err))
	}

	_ = eventlog.Remove(serviceName) // a source left by an earlier install
	if err := eventlog.InstallAsEventCreate(serviceName, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
		return undo(fmt.Errorf("register the event log source: %w", err))
	}
	return res, nil
}

// prepareDataDir creates %ProgramData%\Arkeep with its state and logs folders,
// open to SYSTEM and Administrators only, and checks that it ended up so. It
// refuses to go on with a folder it cannot trust.
func prepareDataDir(l dataLayout) error {
	switch _, err := os.Lstat(l.Dir); {
	case err == nil:
		if err := checkNotRedirected(l.Dir); err != nil {
			return err
		}
		if err := checkOwner(l.Dir); err != nil {
			return err
		}
		if err := restrictDir(l.Dir); err != nil {
			return fmt.Errorf("restrict access: %w", err)
		}
	case errors.Is(err, os.ErrNotExist):
		if err := createRestrictedDir(l.Dir); err != nil {
			return fmt.Errorf("create it restricted to SYSTEM and Administrators: %w", err)
		}
	default:
		return err
	}
	if err := checkRestricted(l.Dir, true); err != nil {
		return err
	}
	for _, sub := range []string{l.StateDir, l.LogsDir} {
		if err := os.MkdirAll(sub, 0o750); err != nil {
			return err
		}
		if err := checkNotRedirected(sub); err != nil {
			return err
		}
		if err := checkOwner(sub); err != nil {
			return err
		}
		if err := checkRestricted(sub, false); err != nil {
			return err
		}
	}
	// What an earlier install or another user left at the top level must be
	// as private as the folder.
	entries, err := os.ReadDir(l.Dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(l.Dir, e.Name())
		if err := checkOwner(p); err != nil {
			return err
		}
		if err := checkRestricted(p, false); err != nil {
			return err
		}
	}
	return nil
}

// writeConfig writes agent.env as the request asks, or keeps the one there.
// It reports whether it wrote the file, and whether the file still lacks a
// required setting.
func writeConfig(l dataLayout, req installRequest) (written, needsConfig bool, err error) {
	_, statErr := os.Stat(l.EnvFile)
	exists := statErr == nil
	if exists {
		if len(req.Settings) == 0 {
			entries, err := envfile.ParseFile(l.EnvFile)
			if err != nil {
				return false, false, err
			}
			return false, missingRequired(entries), nil
		}
		if !req.OverwriteConfig {
			return false, false, fmt.Errorf("%s exists: pass --overwrite-config to replace it with these settings", l.EnvFile)
		}
	}
	data, err := buildConfigFile(req.Settings)
	if err != nil {
		return false, false, err
	}
	// Written beside the file and moved over it, so that a failure leaves the
	// old one whole. The new file inherits the folder's restricted access.
	tmp := l.EnvFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return false, false, err
	}
	if err := checkRestricted(tmp, false); err != nil {
		_ = os.Remove(tmp)
		return false, false, err
	}
	if err := os.Rename(tmp, l.EnvFile); err != nil {
		_ = os.Remove(tmp)
		return false, false, err
	}
	return true, missingRequired(req.Settings), nil
}

// missingRequired reports whether entries lack the server address or the secret.
func missingRequired(entries []envfile.Entry) bool {
	have := map[string]bool{}
	for _, e := range entries {
		if e.Value != "" {
			have[e.Name] = true
		}
	}
	return !have["ARKEEP_SERVER_ADDR"] || !have["ARKEEP_AGENT_SECRET"]
}

// underUserFolder reports whether path is inside a user profile folder.
func underUserFolder(path string) bool {
	vol := filepath.VolumeName(path)
	return strings.HasPrefix(strings.ToLower(path), strings.ToLower(vol+`\Users\`))
}

func (windowsManager) Uninstall(purge bool) error {
	if err := requireElevated(); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager: %w", err)
	}
	defer func() { _ = m.Disconnect() }()
	switch s, err := m.OpenService(serviceName); {
	case err == nil:
		defer func() { _ = s.Close() }()
		if err := stopService(s, defaultStopWait); err != nil {
			return err
		}
		if err := s.Delete(); err != nil {
			return fmt.Errorf("delete the service: %w", err)
		}
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		// Nothing to remove: uninstall can be run again.
	default:
		return fmt.Errorf("open the service: %w", err)
	}
	_ = eventlog.Remove(serviceName)
	if purge {
		dir := layout().Dir
		if err := checkNotRedirected(dir); err == nil {
			if err := os.RemoveAll(dir); err != nil {
				return fmt.Errorf("delete %s: %w", dir, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("not deleting %s: %w", dir, err)
		}
	}
	return nil
}

// openService opens the installed service with the given rights, and returns
// it with a function that closes it. The rights are narrower than what the
// service manager's own helpers ask for, so that `status` works unelevated.
func openService(access uint32) (*mgr.Service, func(), error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to the service manager: %w", err)
	}
	name, err := windows.UTF16PtrFromString(serviceName)
	if err != nil {
		_ = windows.CloseServiceHandle(scm)
		return nil, nil, err
	}
	h, err := windows.OpenService(scm, name, access)
	_ = windows.CloseServiceHandle(scm)
	switch {
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return nil, nil, errNotInstalled
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return nil, nil, errors.New("access denied: run this command from an elevated prompt")
	case err != nil:
		return nil, nil, fmt.Errorf("open the service: %w", err)
	}
	s := &mgr.Service{Name: serviceName, Handle: h}
	return s, func() { _ = s.Close() }, nil
}

func (windowsManager) Start(wait time.Duration) error {
	s, closeService, err := openService(windows.SERVICE_START | windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer closeService()
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("start the service: %w", err)
	}
	if err := waitForState(s, svc.Running, wait); err != nil {
		return err
	}
	// Running is reported at once; see settleTime.
	deadline := time.Now().Add(settleTime)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil {
			return fmt.Errorf("query the service: %w", err)
		}
		if st.State != svc.Running {
			return stoppedEarly(st)
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil
}

func (windowsManager) Stop(wait time.Duration) error {
	s, closeService, err := openService(windows.SERVICE_STOP | windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer closeService()
	return stopService(s, wait)
}

// stopService asks s to stop, if it runs, and waits until it has.
func stopService(s *mgr.Service, wait time.Duration) error {
	if _, err := s.Control(svc.Stop); err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return nil
		}
		return fmt.Errorf("stop the service: %w", err)
	}
	return waitForState(s, svc.Stopped, wait)
}

// waitForState polls until the service is in want. A service that stops while
// it is expected to run has failed: that is reported at once.
func waitForState(s *mgr.Service, want svc.State, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		st, err := s.Query()
		if err != nil {
			return fmt.Errorf("query the service: %w", err)
		}
		if st.State == want {
			return nil
		}
		if want == svc.Running && st.State == svc.Stopped {
			return stoppedEarly(st)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the service is %s after %s, not %s", stateName(st.State), wait, stateName(want))
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func stoppedEarly(st svc.Status) error {
	code := st.ServiceSpecificExitCode
	if st.Win32ExitCode != uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) {
		code = st.Win32ExitCode
	}
	return fmt.Errorf("the service stopped (exit code %d): see %s and the Application event log (source %s)", code, layout().LogFile, serviceName)
}

func (windowsManager) Status() (serviceStatus, error) {
	s, closeService, err := openService(windows.SERVICE_QUERY_STATUS)
	if err != nil {
		if errors.Is(err, errNotInstalled) {
			return serviceStatus{}, nil
		}
		return serviceStatus{}, err
	}
	defer closeService()
	st, err := s.Query()
	if err != nil {
		return serviceStatus{}, fmt.Errorf("query the service: %w", err)
	}
	return serviceStatus{Installed: true, Running: st.State == svc.Running, State: stateName(st.State)}, nil
}

func stateName(s svc.State) string {
	switch s {
	case svc.Stopped:
		return "stopped"
	case svc.StartPending:
		return "start pending"
	case svc.StopPending:
		return "stop pending"
	case svc.Running:
		return "running"
	case svc.ContinuePending:
		return "continue pending"
	case svc.PausePending:
		return "pause pending"
	case svc.Paused:
		return "paused"
	}
	return fmt.Sprintf("state %d", s)
}
