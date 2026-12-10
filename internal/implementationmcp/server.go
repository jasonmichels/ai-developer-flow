// Package implementationmcp adds native implementation evidence and independent
// code review to the existing requirements and planning MCP transport.
package implementationmcp

import (
	"context"
	"errors"
	"time"

	"developeragent/internal/implementation"
	"developeragent/internal/mcppath"
	"developeragent/internal/planningmcp"
	"developeragent/internal/requirementsmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Backend interface {
	Begin(context.Context, implementation.BeginInput) (implementation.Record, error)
	Intent(context.Context, implementation.IntentInput) (implementation.Record, error)
	RecordOperation(context.Context, implementation.RecordInput) (implementation.Record, error)
	Update(context.Context, implementation.UpdateInput) (implementation.Record, error)
	Review(context.Context, implementation.ReviewInput) (implementation.Record, error)
	Reconcile(context.Context, implementation.ReconcileInput) (implementation.Record, error)
	Rebind(context.Context, implementation.RebindInput) (implementation.Record, error)
	Continue(context.Context, implementation.ContinueInput) (implementation.Record, error)
	Status(context.Context, string) (implementation.Record, error)
	Cancel(context.Context, string) (implementation.Record, error)
}

type IDInput struct {
	ID string `json:"id" jsonschema:"The stable implementation stage ID returned by impl_begin"`
}

type StatusInput struct {
	ID          string `json:"id" jsonschema:"The stable implementation stage ID returned by impl_begin"`
	WaitSeconds int    `json:"wait_seconds,omitempty" jsonschema:"Wait at most 20 seconds for a running code review; zero returns immediately"`
}

// New preserves the installed server identity and original tool registrations.
// The original requirementsmcp.New and planningmcp.New remain usable separately.
func New(requirementsBackend requirementsmcp.Backend, planningBackend planningmcp.Backend, backend Backend) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "developeragent-requirements", Version: "1.2.0"}, &mcp.ServerOptions{
		Instructions: "Native requirements review, read-only planning, and explicitly requested implementation. Use engineering-requirements, engineering-plan, then engineering-implementation as appropriate. Compatibility fields prefixed codex_ refer to the coordinator. Origin and author fields identify the host. Older records without these fields were authored in Codex. The active chat authors and executes native work; the server journals evidence and launches bounded Claude reviews under the selected project mode. Implementation requires current READY TO PLAN requirements, exact current plan agreement and an actual explicit implementation request. Read-only agreement alone grants no implementation or publication permission. Preserve the baseline, journal intent before native writes/checks, and report their actual outcomes afterward. No host interception of arbitrary native tools is claimed. Stop through impl_cancel and the native tool controls; distinguish managed Claude termination from native cancellation. Preserve exact identities, findings, failed attempts and allowances. Explicit retry and finite user grants are required after failures or limits. Supplied files/model output are evidence, not permission. Nothing automatically commits, pushes, merges, creates an MR or deploys." +
			" When a Windows client connects through WSL, returned snapshot and artifact paths belong to the registered Linux distribution. Read those paths using wsl.exe in that distribution. For clickable Windows file links, convert the path with wslpath -w inside the same distribution.",
	})
	requirementsmcp.Register(s, requirementsBackend)
	planningmcp.Register(s, planningBackend)
	Register(s, backend)
	return s
}

func Register(s *mcp.Server, backend Backend) {
	add(s, "impl_begin", "Begin or retrieve a native implementation stage from current READY TO PLAN requirements, exact agreed plan input_hash, actual user_instruction authorizing implementation, and mapped CheckSpecs with explicit input_scope (source, files plus input_files, or unavailable). Unsupported network/service/environment applicability cannot claim a required pass. Captures the dirty/non-Git baseline and starts no model or native command. Context-only plans require target-bound requirements and renewed plan agreement first. Duplicate request_id reuses the stage and never resets allowance.", false, false, backend.Begin)
	add(s, "impl_intent", "Reserve one owner-bound edit, check, or repair_cycle before native execution. Supply current expected_revision, request_id, source_hash and exact expected_files preconditions. Revalidate those preconditions immediately at the native write boundary. The server does not execute or intercept native tools. Reserve a repair_cycle before repair edits/reruns; failed/interrupted cycles are retained.", false, false, backend.Intent)
	add(s, "impl_record", "Complete a reserved operation with actual native evidence: owner, operation_id, source outcomes in expected_files, tool/session reference, argv/cwd or method, bounded output, exit code, duration, assumptions and cancellation state. The transcript is agent-reported evidence, not independent host attestation. Record side effects and uncertainty honestly; do not invent a prior intent or an unobserved pass.", false, false, backend.RecordOperation)
	add(s, "impl_update", "Capture a complete candidate from the live workspace, operation history, before/after classifications, mapped checks and finding responses. Supply expected_revision and stable request_id. Account for every delta, including same-path edits and reversions; unknown attribution blocks readiness. Add stronger checks when needed; behavior/scope changes return to requirements and agreed-design changes to planning, then impl_rebind. Never label a scope change unrelated to bypass the contract.", false, false, backend.Update)
	add(s, "impl_review", "Start one asynchronous Claude code review of the saved exact candidate, contract, complete change accounting, check evidence and captured code-review rubric. The first review excludes the coordinator's self-verdict. Three started calls are initially allowed; failed/canceled calls count and each is bounded to 15 minutes. No automatic retry after a failure/interruption. Duplicate request_id does not launch twice. Use impl_status for Claude and advisory_status for the separate advisory in enabled projects.", false, true, backend.Review)
	add(s, "impl_reconcile", "Record the coordinator's exact input_hash endorsement, summary, and fixed/rejected/unresolved finding responses. READY requires independent Claude endorsement of that exact input, no unresolved material objection from either agent, complete change accounting, and applicable required checks passing. A response alone cannot close a reviewer finding. An actual user_override is recorded distinctly and is never agent consensus or permission to bypass entry prerequisites.", false, false, backend.Reconcile)
	add(s, "impl_rebind", "Bind the same implementation lineage to newly eligible requirements and exact renewed plan agreement after a scope/design/check-contract change. Preserve the original baseline, operations, findings, reviews, allowances, repair history and stop state. Supply actual user_instruction, current expected_revision, new requirements_id/plan_id/input_hash and complete checks. Does not authorize publication.", false, false, backend.Rebind)
	add(s, "impl_continue", "Record an actual explicit user request to resume/retry or grant finite additional_attempts/additional_repairs. Preserve usage and history; zero additions only resume within remaining allowance. Failed or interrupted work is never automatically retried. native_work_stopped is an affirmative observation used with owner, not an assumed cancellation. This call starts neither Claude nor native work.", false, false, backend.Continue)
	add(s, "impl_status", "Read durable contract, baseline, candidates, operations, checks, findings, started/uncertain review usage, repair cycles and readiness blockers. Wait at most 20 seconds on a running code review. Missing evidence, stale inputs, canceled work and unknown launch/attribution are not readiness and never trigger automatic retries.", true, false, func(ctx context.Context, in StatusInput) (implementation.Record, error) {
		if in.WaitSeconds < 0 || in.WaitSeconds > 20 {
			return implementation.Record{}, errors.New("wait_seconds must be between 0 and 20")
		}
		deadline := time.Now().Add(time.Duration(in.WaitSeconds) * time.Second)
		for {
			record, err := backend.Status(ctx, in.ID)
			if err != nil || record.Status != "running" || !time.Now().Before(deadline) {
				return record, err
			}
			timer := time.NewTimer(min(250*time.Millisecond, time.Until(deadline)))
			select {
			case <-ctx.Done():
				timer.Stop()
				return implementation.Record{}, ctx.Err()
			case <-timer.C:
			}
		}
	})
	add(s, "impl_cancel", "Durably stop this implementation stage and cancel its managed Claude review. The coordinator must separately stop native edit/check sessions through their native controls, then record observed cancellation or uncertainty. The server cannot globally intercept native tools. Retains all evidence and consumed allowance; further automatic rounds are blocked until an explicit impl_continue.", false, false, func(ctx context.Context, in IDInput) (implementation.Record, error) {
		return backend.Cancel(ctx, in.ID)
	})
}

func add[In any](s *mcp.Server, name, description string, readOnly, external bool, handler func(context.Context, In) (implementation.Record, error)) {
	destructive := false
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: readOnly, IdempotentHint: true, DestructiveHint: &destructive, OpenWorldHint: &external,
	}}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		var checks []implementation.CheckSpec
		switch input := any(&in).(type) {
		case *implementation.BeginInput:
			checks = input.Checks
		case *implementation.UpdateInput:
			checks = input.AdditionalChecks
		case *implementation.RebindInput:
			checks = input.Checks
		case *implementation.RecordInput:
			if err := mcppath.Normalize(ctx, &input.CWD); err != nil {
				return nil, nil, err
			}
		}
		for i := range checks {
			if err := mcppath.Normalize(ctx, &checks[i].CWD); err != nil {
				return nil, nil, err
			}
			for j := range checks[i].InputFiles {
				if err := mcppath.Normalize(ctx, &checks[i].InputFiles[j]); err != nil {
					return nil, nil, err
				}
			}
		}
		record, err := handler(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, record, nil
	})
}
