//go:build !darwin

package runner

import "errors"

func SandboxAvailable() bool { return false }
func sandboxCommand(string, []string, string, string, bool, string, ...string) (string, []string, string, error) {
	return "", nil, "", errors.New("whole-process isolation is currently implemented on macOS only; refusing unsandboxed execution")
}
