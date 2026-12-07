//go:build !linux

package runner

import "errors"

func RunSandboxProxyExec([]string) (int, error) {
	return 1, errors.New("the sandbox proxy helper requires Linux")
}
