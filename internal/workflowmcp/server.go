// Package workflowmcp adds consultation and task discovery to the native
// requirements, planning, and implementation MCP server.
package workflowmcp

import (
	"context"
	"errors"
	"time"

	"developeragent/internal/consultation"
	"developeragent/internal/implementationmcp"
	"developeragent/internal/mcppath"
	"developeragent/internal/planningmcp"
	"developeragent/internal/requirementsmcp"
	"developeragent/internal/workflowcatalog"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Consultations interface {
	Start(context.Context, consultation.StartInput) (consultation.Record, error)
	Status(context.Context, string) (consultation.Record, error)
	Cancel(context.Context, string) (consultation.Record, error)
	Continue(context.Context, consultation.ContinueInput) (consultation.Record, error)
}

type Catalog interface {
	Find(context.Context, workflowcatalog.FindInput) (workflowcatalog.Page, error)
	Status(context.Context, workflowcatalog.StatusInput) (workflowcatalog.Intent, error)
	RecordIntent(context.Context, workflowcatalog.RecordIntentInput) (workflowcatalog.Intent, error)
}

func New(requirements requirementsmcp.Backend, plans planningmcp.Backend, implementation implementationmcp.Backend, consultations Consultations, catalog Catalog) *mcp.Server {
	s := implementationmcp.New(requirements, plans, implementation)
	Register(s, consultations, catalog)
	return s
}

type consultationID struct {
	ID string `json:"id" jsonschema:"The stable consultation ID returned by consult_start"`
}

type consultationStatus struct {
	ID          string `json:"id" jsonschema:"The stable consultation ID returned by consult_start"`
	WaitSeconds int    `json:"wait_seconds,omitempty" jsonschema:"Wait zero to 20 seconds for a running consultation"`
}

func Register(s *mcp.Server, consultations Consultations, catalog Catalog) {
	add(s, "consult_start", "Use the ask-claude skill to start one read-only Claude opinion on the user's question, supplied context, and optional selected task or standalone workspace. Task stage is requirements, plan, or implementation. Task references use saved evidence unless use_current_source is true. Results are advisory and never alter task approvals or review allowance. Supply a stable request_id, then poll consult_status.", false, true, consultations.Start)
	add(s, "consult_status", "Read saved consultation results, exact evidence, freshness, and used or uncertain calls. Optionally wait up to 20 seconds for running work. Return Claude's answer separately from the current chat's assessment.", true, false, func(ctx context.Context, in consultationStatus) (consultation.Record, error) {
		if in.WaitSeconds < 0 || in.WaitSeconds > 20 {
			return consultation.Record{}, errors.New("wait_seconds must be between 0 and 20")
		}
		deadline := time.Now().Add(time.Duration(in.WaitSeconds) * time.Second)
		for {
			result, err := consultations.Status(ctx, in.ID)
			if err != nil || result.Status != "running" || !time.Now().Before(deadline) {
				return result, err
			}
			timer := time.NewTimer(min(250*time.Millisecond, time.Until(deadline)))
			select {
			case <-ctx.Done():
				timer.Stop()
				return consultation.Record{}, ctx.Err()
			case <-timer.C:
			}
		}
	})
	add(s, "consult_cancel", "Stop this managed consultation and retain its evidence and consumed allowance. Subsequent attempts require explicit user direction.", false, false, func(ctx context.Context, in consultationID) (consultation.Record, error) {
		return consultations.Cancel(ctx, in.ID)
	})
	add(s, "consult_continue", "Start one explicit follow-up or requested retry on the same consultation. Quote actual user_instruction and include expected_revision and a stable request_id. additional_calls is a finite user grant; a follow-up defaults to one call if the existing allowance is spent. Preserve prior evidence and usage.", false, true, consultations.Continue)
	add(s, "workflow_find", "Use the engineering-workflow skill to find saved tasks. The default project scope requires the canonical repository_path. Set scope to all or context-only only when requested. Returns paginated local metadata and stage identities by requirements lineage. Select the intended record, then read its actual stage status before resuming.", true, false, catalog.Find)
	add(s, "workflow_status", "Read the selected task's private coordination checkpoint using requirements_id and its exact repository_path, or no repository_path for a context-only task. Resolve current stage evidence separately through the stage status tools.", true, false, catalog.Status)
	add(s, "workflow_record_intent", "Record actual user direction for a selected task and target. Actions are configure, authorize, pause, resume, and revoke. Stop after requirements, plan, or handoff. Authorization requires the user's actual explicit implementation instruction and does not replace fresh stage agreement or authorize publication. This tool only records intent. Supply current requirements_revision, expected_revision, and a stable request_id.", false, false, catalog.RecordIntent)
}

func add[In, Out any](s *mcp.Server, name, description string, readOnly, external bool, handler func(context.Context, In) (Out, error)) {
	destructive := false
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: readOnly, IdempotentHint: true, DestructiveHint: &destructive, OpenWorldHint: &external,
	}}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		var project *string
		switch input := any(&in).(type) {
		case *consultation.StartInput:
			project = &input.WorkspacePath
		case *workflowcatalog.FindInput:
			project = &input.RepositoryPath
		case *workflowcatalog.StatusInput:
			project = &input.RepositoryPath
		case *workflowcatalog.RecordIntentInput:
			project = &input.RepositoryPath
		}
		if project != nil {
			if err := mcppath.Normalize(ctx, project); err != nil {
				return nil, nil, err
			}
		}
		result, err := handler(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, result, nil
	})
}
