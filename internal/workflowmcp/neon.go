package workflowmcp

import (
	"context"
	"errors"
	"time"

	"developeragent/internal/pairedreview"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type neonLookup struct {
	Stage   string `json:"stage" jsonschema:"requirements, plan, or implementation"`
	ID      string `json:"id" jsonschema:"Formal stage record ID"`
	Attempt int    `json:"attempt,omitempty" jsonschema:"Positive formal review attempt number, or zero for the latest recorded advisory"`
	Wait    int    `json:"wait_seconds,omitempty" jsonschema:"Wait up to 20 seconds for the current advisory"`
}

func RegisterNeonStatus(s *mcp.Server, manager *pairedreview.Manager) {
	add(s, "neon_status", "Read the optional Neon High advisory for an accepted requirements, plan, or code review. Status never launches a model and never changes the formal gate. Supply the stage record ID and exact attempt when available.", true, false, func(ctx context.Context, in neonLookup) (pairedreview.Status, error) {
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
