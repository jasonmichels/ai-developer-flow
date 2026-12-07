//go:build !darwin && !linux

package runner

import "errors"

func SandboxAvailable() bool { return false }
func sandboxCommand(string, []string, string, string, bool, string, ...string) (string, []string, string, error) {
	return "", nil, "", errors.New("whole-process isolation is unavailable on this operating system; use macOS or Linux/WSL for read-only Claude reviews")
}
