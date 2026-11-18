package requirementsmcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fixtureReviewer struct{}

func (fixtureReviewer) Run(_ context.Context, _ runner.Request) (runner.Result, error) {
	return runner.Result{Provider: "claude", Completed: true, ExitCode: 0, Output: `{"report":"# Requirements review\nR1: Display the supplied greeting. Evidence: Stated in context. No clarification questions needed.","gate":"READY TO PLAN","concerns":[]}`}, nil
}

func TestMCPRequirementsRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	service, err := requirements.Open(t.TempDir(), fixtureReviewer{})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := New(service).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "requirements-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	listed, err := session.ListTools(ctx, nil)
	if err != nil || len(listed.Tools) != 5 {
		t.Fatalf("expected exactly five requirements tools: %#v %v", listed, err)
	}
	want := map[string]bool{"requirements_begin": true, "requirements_review": true, "requirements_status": true, "requirements_reconcile": true, "requirements_cancel": true}
	for _, tool := range listed.Tools {
		if !want[tool.Name] {
			t.Fatalf("unexpected tool %s", tool.Name)
		}
		if tool.Name == "requirements_review" && (tool.Annotations == nil || tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint) {
			t.Fatal("Claude call must disclose external interaction")
		}
	}
	call := func(name string, arguments any) requirements.Record {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
		if err != nil || result.IsError {
			t.Fatalf("%s: %#v %v", name, result, err)
		}
		b, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var record requirements.Record
		if err := json.Unmarshal(b, &record); err != nil || record.ID == "" {
			t.Fatalf("missing structured review result: %s %v", b, err)
		}
		return record
	}
	record := call("requirements_begin", requirements.BeginInput{Context: "R1: Display the supplied greeting verbatim. This is a context-only review; no repository was supplied."})
	record = call("requirements_review", requirements.ReviewInput{ID: record.ID, CodexAssessment: "# Codex requirements review\nR1: Display the supplied greeting verbatim. Evidence: Stated. No repository behavior verified."})
	for record.ClaudeAssessment == nil && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
		record = call("requirements_status", StatusInput{ID: record.ID, WaitSeconds: 1})
		if record.Error != "" {
			t.Fatal(record.Error)
		}
	}
	if record.ClaudeAssessment == nil || record.ClaudeAssessment.Gate != "READY TO PLAN" {
		t.Fatalf("missing independent report: %#v", record)
	}
	stale, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "requirements_reconcile", Arguments: requirements.ReconcileInput{ID: record.ID, ExpectedRevision: record.Revision - 1, FinalAssessment: "Stale report", Gate: "READY TO PLAN", Decisions: []requirements.Decision{}}})
	if err == nil && !stale.IsError {
		t.Fatal("stale reconciliation was accepted over MCP")
	}
	record = call("requirements_reconcile", requirements.ReconcileInput{ID: record.ID, ExpectedRevision: record.Revision, FinalAssessment: "# Reconciled requirements\nR1: Display the supplied greeting verbatim. No clarification questions needed. No implementation authorized.", Gate: "READY TO PLAN", Decisions: []requirements.Decision{}})
	if record.FinalAssessment == "" || record.Gate != "READY TO PLAN" || record.Artifacts.Final == "" {
		t.Fatalf("missing final handoff: %#v", record)
	}
	invalid, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "requirements_begin", Arguments: map[string]any{"context": 123}})
	if err == nil && !invalid.IsError {
		t.Fatal("invalid input type bypassed MCP schema validation")
	}
}
