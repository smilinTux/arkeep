//go:build !windows

package main

import "github.com/spf13/cobra"

// The Windows service support is built for Windows only (service_windows.go).
// Elsewhere the agent is started by systemd, launchd or a container runtime,
// and these hooks do nothing.

// runAsServiceIfNeeded reports whether the process was started by a service
// manager and has run as that service. It never is outside Windows.
func runAsServiceIfNeeded() (bool, error) { return false, nil }

// addServiceCommand adds the `service` command, which only exists on Windows.
func addServiceCommand(*cobra.Command) {}

// defaultEnvFile is the configuration file read when ARKEEP_ENV_FILE is not
// set. There is none outside Windows: systemd and Docker load the environment.
func defaultEnvFile() string { return "" }

// serviceStateDir is the state directory of the agent running as a service.
func serviceStateDir() string { return "" }

// defaultLogFile is the log file of the agent running as a service.
func defaultLogFile() string { return "" }
