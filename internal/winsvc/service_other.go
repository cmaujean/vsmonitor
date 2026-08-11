//go:build !windows

package winsvc

import (
	"context"
	"errors"
)

// Supported reports whether this build can manage Windows services.
const Supported = false

// ErrUnsupported is returned by every service operation off Windows.
var ErrUnsupported = errors.New("Windows services are only available on Windows; run vsmonitor directly, or use systemd")

// IsService always reports false off Windows.
func IsService() bool { return false }

// Run is not available off Windows.
func Run(func(context.Context) error) error { return ErrUnsupported }

// Install is not available off Windows.
func Install(string) error { return ErrUnsupported }

// Uninstall is not available off Windows.
func Uninstall() error { return ErrUnsupported }

// Start is not available off Windows.
func Start() error { return ErrUnsupported }

// Stop is not available off Windows.
func Stop() error { return ErrUnsupported }

// Status is not available off Windows.
func Status() (string, error) { return "", ErrUnsupported }
