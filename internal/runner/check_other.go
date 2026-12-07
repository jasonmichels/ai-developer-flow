//go:build !linux

package runner

import "errors"

func RunSandboxCheckExec([]string) (int, error) {
	return 1, errors.New("the sandbox check helper requires Linux")
}
