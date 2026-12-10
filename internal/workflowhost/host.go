// Package workflowhost identifies the coordinator from the MCP registration.
// Historical records without attribution were created by Codex.
package workflowhost

import "fmt"

const (
	Codex       = "codex"
	Antigravity = "antigravity"
)

func Validate(host string) error {
	if host != Codex && host != Antigravity {
		return fmt.Errorf("unknown workflow host %q (use codex or antigravity)", host)
	}
	return nil
}

func Name(saved string) string {
	if saved == "" {
		return Codex
	}
	return saved
}

// Coordinator is configured before the service starts handling requests.
type Coordinator struct{ Host string }

func (c Coordinator) Lead() string { return Name(c.Host) }
