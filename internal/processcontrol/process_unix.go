//go:build darwin || linux

// Package processcontrol applies bounded process-group cancellation to local
// provider and metadata subprocesses. It does not grant execution permissions.
package processcontrol

import (
	"os"
	"os/exec"
	"syscall"
)

// Configure isolates the child in a process group and makes context
// cancellation terminate that group, including ordinary descendants.
func Configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
}

// Cleanup terminates descendants remaining in the child's process group after
// the direct child exits. Deliberately detached sessions are outside this group.
func Cleanup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
