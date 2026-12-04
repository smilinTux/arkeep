//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

// Event Log identifiers. The source is installed with EventCreate.exe as its
// message file, which supports identifiers 1 to 1000.
const (
	eventStarted  uint32 = 1
	eventStopping uint32 = 2
	eventStopped  uint32 = 3
	eventFailed   uint32 = 4
)

// stopWaitHint is what the service manager is told to expect from a stop: the
// agent waits up to 30 seconds for the job it is running, after the 15 that
// restic gets to leave its repository.
const stopWaitHint = 60 * time.Second

// inService reports whether the service manager started this process.
var inService = sync.OnceValue(func() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
})

// programData returns the machine's %ProgramData% folder.
func programData() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, windows.KF_FLAG_DEFAULT); err == nil {
		return p
	}
	if p := os.Getenv("ProgramData"); p != "" {
		return p
	}
	return `C:\ProgramData`
}

func layout() dataLayout { return newDataLayout(programData()) }

// defaultEnvFile is the configuration file the agent reads when it exists, as a
// service and from a console alike: %ProgramData%\Arkeep\agent.env.
func defaultEnvFile() string { return layout().EnvFile }

// serviceStateDir is where the service keeps its state: not in the profile of
// LocalSystem, which no administrator would look in.
func serviceStateDir() string {
	if inService() {
		return layout().StateDir
	}
	return ""
}

// defaultLogFile is where the service writes its log: it has no console.
func defaultLogFile() string {
	if inService() {
		return layout().LogFile
	}
	return ""
}

// addServiceCommand adds `arkeep-agent service` to the root command.
func addServiceCommand(root *cobra.Command) {
	root.AddCommand(newServiceCmd(windowsManager{}))
}

// runAsServiceIfNeeded runs the agent as a service when the service manager
// started this process. It returns whether it did, and the service's error.
func runAsServiceIfNeeded() (bool, error) {
	if !inService() {
		return false, nil
	}
	return true, svc.Run(serviceName, agentService{})
}

// agentService is the service handler: it runs the agent's command line, as
// the console does, and turns the service manager's stop and shutdown requests
// into the cancellation that SIGTERM is on Linux. The agent then does what it
// does there: stops taking jobs, gives the running restic its grace period,
// and exits within 30 seconds.
type agentService struct{}

func (agentService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	events := openEventLog()
	defer events.close()

	status <- svc.Status{State: svc.StartPending, WaitHint: uint32((15 * time.Second).Milliseconds())}
	keepCrashOutput()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- execute(ctx, os.Args[1:]) }()

	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	events.info(eventStarted, "The Arkeep agent service started. Its log is "+layout().LogFile)

	for {
		select {
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				events.info(eventStopping, "The Arkeep agent service is stopping.")
				status <- svc.Status{State: svc.StopPending, WaitHint: uint32(stopWaitHint.Milliseconds())}
				cancel()
				return finishStop(done, status, events)
			}
		case err := <-done:
			// The agent ended without being asked to: report it as a failure so
			// that the service manager's recovery actions restart it.
			if err == nil {
				err = fmt.Errorf("the agent exited without a stop request")
			}
			events.errorf(eventFailed, "The Arkeep agent service failed: %v", err)
			return true, 1
		}
	}
}

// finishStop waits for the agent to return after its context was cancelled,
// telling the service manager it is still working.
func finishStop(done <-chan error, status chan<- svc.Status, events eventLog) (bool, uint32) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for checkpoint := uint32(1); ; checkpoint++ {
		select {
		case err := <-done:
			if err != nil {
				events.errorf(eventFailed, "The Arkeep agent service stopped with an error: %v", err)
				return true, 1
			}
			events.info(eventStopped, "The Arkeep agent service stopped.")
			return false, 0
		case <-tick.C:
			status <- svc.Status{State: svc.StopPending, CheckPoint: checkpoint, WaitHint: uint32(stopWaitHint.Milliseconds())}
		}
	}
}

// keepCrashOutput sends what the Go runtime prints when the agent dies, a
// panic and its goroutines, to a file: a service has no standard error.
func keepCrashOutput() {
	l := layout()
	if os.MkdirAll(l.LogsDir, 0o750) != nil {
		return
	}
	if info, err := os.Stat(l.CrashLog); err == nil && info.Size() > 1<<20 {
		_ = os.Remove(l.CrashLog)
	}
	f, err := os.OpenFile(l.CrashLog, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	// The file stays open for the life of the process: the runtime writes to
	// it while it is dying.
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

// eventLog writes to the Windows Event Log, under the service's name. It does
// nothing when the log cannot be opened: the file log still has everything.
type eventLog struct{ l *eventlog.Log }

func openEventLog() eventLog {
	l, err := eventlog.Open(serviceName)
	if err != nil {
		return eventLog{}
	}
	return eventLog{l: l}
}

func (e eventLog) info(id uint32, msg string) {
	if e.l != nil {
		_ = e.l.Info(id, msg)
	}
}

func (e eventLog) errorf(id uint32, format string, args ...any) {
	if e.l != nil {
		_ = e.l.Error(id, fmt.Sprintf(format, args...))
	}
}

func (e eventLog) close() {
	if e.l != nil {
		_ = e.l.Close()
	}
}
