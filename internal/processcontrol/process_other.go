//go:build !darwin && !linux

package processcontrol

import "os/exec"

// Configure preserves the existing platform fallback. Provider execution still
// requires the runner's separate supported-platform sandbox checks.
func Configure(cmd *exec.Cmd) {}

// Cleanup is a no-op where process-group cleanup is not implemented.
func Cleanup(cmd *exec.Cmd) {}
