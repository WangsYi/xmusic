//go:build !windows

package pkg

import "os/exec"

// HideConsoleWindow is a no-op on non-Windows platforms.
func HideConsoleWindow(cmd *exec.Cmd) {}
