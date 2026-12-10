package workflowmcp

import (
	"context"
	"errors"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
	"developeragent/internal/workflowhost"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type neonLookup struct {
	Stage   string `json:"stage" jsonschema:"requirements, plan, or implementation"`
	ID      string `json:"id" jsonschema:"Formal stage record ID"`
	Attempt int    `json:"attempt,omitempty" jsonschema:"Positive formal review attempt number, or zero for the latest recorded advisory"`
	Wait    int    `json:"wait_seconds,omitempty" jsonschema:"Wait up to 20 seconds for the current advisory"`
}

func RegisterNeonStatus(s *mcp.Server, manager *pairedreview.Manager) {
	registerAdvisoryLookup(s, manager, workflowhost.Codex, "neon_status")
}

func RegisterAdvisoryStatus(s *mcp.Server, manager *pairedreview.Manager, host string) {
	registerAdvisoryLookup(s, manager, host, "advisory_status")
}

func registerAdvisoryLookup(s *mcp.Server, manager *pairedreview.Manager, host, name string) {
	add(s, name, "Read the optional advisory for a formal stage and attempt. The provider field identifies the reviewer. Status never starts a model or changes an approval.", true, false, func(ctx context.Context, in neonLookup) (pairedreview.Status, error) {
		var zero pairedreview.Status
		if in.Wait < 0 || in.Wait > 20 || in.Attempt < 0 || in.ID == "" {
			return zero, errors.New("invalid advisory lookup or wait duration")
		}
		if in.Stage == "plan" {
			in.Stage = "planning"
		}
		if in.Stage != "requirements" && in.Stage != "planning" && in.Stage != "implementation" {
			return zero, errors.New("unknown review stage")
		}

		deadline := time.Now().Add(time.Duration(in.Wait) * time.Second)
		for {
			r, e := manager.Status(ctx, in.Stage, in.ID, in.Attempt)
			if manager == nil && host == workflowhost.Antigravity {
				r.Provider, r.RequestedModel = "codex", runner.CodexDefaultModel
			}
			if e != nil || !(r.Status == "running" || r.Status == "pending") || !time.Now().Before(deadline) {
				return r, e
			}
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	})
}
