package workflow_test

import (
	"fmt"
	"os"
	"testing"

	"developeragent/internal/runner"
)

// Bubblewrap re-executes the current binary as the in-namespace entry point.
// Dispatch it here too so adapter tests exercise the production runner.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		var code int
		var err error
		switch os.Args[1] {
		case "sandbox-check-exec":
			code, err = runner.RunSandboxCheckExec(os.Args[2:])
		case "sandbox-proxy-exec":
			code, err = runner.RunSandboxProxyExec(os.Args[2:])
		default:
			os.Exit(m.Run())
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}
