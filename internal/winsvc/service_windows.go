//go:build windows

// Package winsvc installs and runs vsmonitor as a Windows service.
package winsvc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Supported reports whether this build can manage Windows services.
const Supported = true

// IsService reports whether the process was started by the service control
// manager rather than from a console.
func IsService() bool {
	inService, err := svc.IsWindowsService()
	return err == nil && inService
}

// Run hands control to the service control manager, running fn until Windows
// asks the service to stop, at which point fn's context is cancelled.
func Run(fn func(context.Context) error) error {
	return svc.Run(Name, &handler{run: fn})
}

type handler struct {
	run func(context.Context) error
}

// Execute implements svc.Handler.
func (h *handler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown

	status <- svc.Status{State: svc.StartPending}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	finished := make(chan error, 1)
	go func() { finished <- h.run(ctx) }()

	status <- svc.Status{State: svc.Running, Accepts: accepted}

	for {
		select {
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				status <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				// Give the monitor a moment to finish the current check, but
				// do not let a hung request block Windows shutdown.
				select {
				case <-finished:
				case <-time.After(stopTimeout):
				}
				return false, 0
			}

		case err := <-finished:
			if err != nil {
				return false, 1
			}
			return false, 0
		}
	}
}

const stopTimeout = 15 * time.Second

// Install registers the service, pointing it at this executable and configPath.
//
// A service starts with its working directory set to the system directory, so
// configPath is stored as an absolute path.
func Install(configPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating executable: %w", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return fmt.Errorf("resolving executable path: %w", err)
	}

	configPath, err = filepath.Abs(configPath)
	if err != nil {
		return fmt.Errorf("resolving config path: %w", err)
	}
	if _, err := os.Stat(configPath); err != nil {
		return fmt.Errorf("config file %s: %w", configPath, err)
	}

	manager, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connecting to the service manager (run as administrator): %w", err)
	}
	defer manager.Disconnect()

	if existing, err := manager.OpenService(Name); err == nil {
		existing.Close()
		return fmt.Errorf("service %q is already installed", Name)
	}

	service, err := manager.CreateService(Name, exe, mgr.Config{
		DisplayName:  DisplayName,
		Description:  Description,
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
	}, "-config", configPath)
	if err != nil {
		return fmt.Errorf("creating service: %w", err)
	}
	defer service.Close()

	// Restart automatically if the process dies, backing off after repeated
	// failures. The reset period means an isolated crash does not count
	// against a later one.
	recovery := []mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 120 * time.Second},
	}
	if err := service.SetRecoveryActions(recovery, uint32((24 * time.Hour).Seconds())); err != nil {
		// The service is installed and usable; only auto-restart is missing.
		return fmt.Errorf("service installed, but setting recovery actions failed: %w", err)
	}

	return nil
}

// Uninstall stops the service if needed and removes it.
func Uninstall() error {
	manager, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connecting to the service manager (run as administrator): %w", err)
	}
	defer manager.Disconnect()

	service, err := manager.OpenService(Name)
	if err != nil {
		return fmt.Errorf("service %q is not installed", Name)
	}
	defer service.Close()

	// Removal succeeds on a running service but leaves it marked for deletion
	// until the process exits, which is confusing. Stop it first.
	if status, err := service.Query(); err == nil && status.State != svc.Stopped {
		if _, err := service.Control(svc.Stop); err == nil {
			waitFor(service, svc.Stopped, stopTimeout)
		}
	}

	if err := service.Delete(); err != nil {
		return fmt.Errorf("removing service: %w", err)
	}
	return nil
}

// Start starts the installed service.
func Start() error {
	return withService(func(service *mgr.Service) error {
		if err := service.Start(); err != nil {
			return fmt.Errorf("starting service: %w", err)
		}
		return nil
	})
}

// Stop stops the installed service and waits for it to settle.
func Stop() error {
	return withService(func(service *mgr.Service) error {
		if _, err := service.Control(svc.Stop); err != nil {
			return fmt.Errorf("stopping service: %w", err)
		}
		waitFor(service, svc.Stopped, stopTimeout)
		return nil
	})
}

// Status describes the current service state.
func Status() (string, error) {
	var state string
	err := withService(func(service *mgr.Service) error {
		status, err := service.Query()
		if err != nil {
			return fmt.Errorf("querying service: %w", err)
		}
		state = describe(status.State)
		return nil
	})
	return state, err
}

func withService(fn func(*mgr.Service) error) error {
	manager, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connecting to the service manager (run as administrator): %w", err)
	}
	defer manager.Disconnect()

	service, err := manager.OpenService(Name)
	if err != nil {
		return fmt.Errorf("service %q is not installed", Name)
	}
	defer service.Close()

	return fn(service)
}

func waitFor(service *mgr.Service, want svc.State, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		status, err := service.Query()
		if err != nil || status.State == want {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func describe(state svc.State) string {
	switch state {
	case svc.Stopped:
		return "stopped"
	case svc.StartPending:
		return "starting"
	case svc.StopPending:
		return "stopping"
	case svc.Running:
		return "running"
	case svc.ContinuePending:
		return "continue pending"
	case svc.PausePending:
		return "pause pending"
	case svc.Paused:
		return "paused"
	default:
		return fmt.Sprintf("unknown (%d)", state)
	}
}
