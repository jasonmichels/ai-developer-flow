package planningmcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"developeragent/internal/planning"
	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type requirementsReviewer struct{}

func (requirementsReviewer) Run(context.Context, runner.Request) (runner.Result, error) {
	return runner.Result{Completed: true, ExitCode: 0, Output: `{"report":"R1: Preserve the supplied greeting.","gate":"READY TO PLAN","concerns":[]}`}, nil
}

type routingBackend struct {
	called      string
	input       any
	statusCalls int
}

func (b *routingBackend) result(name string, input any) (planning.Record, error) {
	b.called, b.input = name, input
	return planning.Record{ID: "stage", Revision: 3, Status: "draft", Allowance: 3}, nil
}
func (b *routingBackend) Begin(_ context.Context, in planning.BeginInput) (planning.Record, error) {
	return b.result("begin", in)
}
func (b *routingBackend) Update(_ context.Context, in planning.UpdateInput) (planning.Record, error) {
	return b.result("update", in)
}
func (b *routingBackend) Review(_ context.Context, in planning.ReviewInput) (planning.Record, error) {
	return b.result("review", in)
}
func (b *routingBackend) Reconcile(_ context.Context, in planning.ReconcileInput) (planning.Record, error) {
	return b.result("reconcile", in)
}
func (b *routingBackend) Continue(_ context.Context, in planning.ContinueInput) (planning.Record, error) {
	return b.result("continue", in)
}
func (b *routingBackend) Status(_ context.Context, id string) (planning.Record, error) {
	b.statusCalls++
	return b.result("status", id)
}
func (b *routingBackend) Cancel(_ context.Context, id string) (planning.Record, error) {
	return b.result("cancel", id)
}

func TestCombinedMCPPreservesRequirementsAndRoutesPlanning(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	requirementsService, err := requirements.Open(t.TempDir(), requirementsReviewer{})
	if err != nil {
		t.Fatal(err)
	}
	defer requirementsService.Close()
	plans := &routingBackend{}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := New(requirementsService, plans).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "planning-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	listed, err := session.ListTools(ctx, nil)
	if err != nil || len(listed.Tools) != 12 {
		t.Fatalf("expected five requirements and seven planning tools: %#v %v", listed, err)
	}
	want := map[string]bool{
		"requirements_begin": true, "requirements_review": true, "requirements_status": true, "requirements_reconcile": true, "requirements_cancel": true,
		"plan_begin": true, "plan_update": true, "plan_review": true, "plan_reconcile": true, "plan_continue": true, "plan_status": true, "plan_cancel": true,
	}
	for _, tool := range listed.Tools {
		if !want[tool.Name] {
			t.Fatal("unexpected tool", tool.Name)
		}
		delete(want, tool.Name)
		if tool.Annotations == nil || tool.Annotations.OpenWorldHint == nil {
			t.Fatal("missing external interaction annotation", tool.Name)
		}
		if *tool.Annotations.OpenWorldHint != (tool.Name == "requirements_review" || tool.Name == "plan_review") {
			t.Fatal("incorrect external interaction annotation", tool.Name)
		}
	}
	if len(want) != 0 {
		t.Fatal("missing tools", want)
	}
	// An original requirements client can still begin a review through the same
	// combined transport and receives the same structured requirements record.
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "requirements_begin", Arguments: requirements.BeginInput{Context: "Preserve the supplied greeting."}})
	if err != nil || result.IsError {
		t.Fatalf("requirements begin failed: %#v %v", result, err)
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var original requirements.Record
	if err := json.Unmarshal(encoded, &original); err != nil || original.ID == "" || original.Status != "ready" {
		t.Fatalf("requirements result contract changed: %s %v", encoded, err)
	}

	for _, tc := range []struct {
		name, method string
		input        any
	}{
		{"plan_begin", "begin", planning.BeginInput{RequirementsID: original.ID, RequestID: "begin-1"}},
		{"plan_update", "update", planning.UpdateInput{ID: "stage", ExpectedRevision: 3, RequestID: "update-1", Plan: "Exact plan", Responses: []planning.Response{}}},
		{"plan_review", "review", planning.ReviewInput{ID: "stage", ExpectedRevision: 3, RequestID: "review-1"}},
		{"plan_reconcile", "reconcile", planning.ReconcileInput{ID: "stage", ExpectedRevision: 3, RequestID: "reconcile-1", InputHash: "exact-input", Responses: []planning.Response{}, CodexEndorsed: true, Summary: "No unresolved concerns"}},
		{"plan_continue", "continue", planning.ContinueInput{ID: "stage", ExpectedRevision: 3, RequestID: "continue-1", UserInstruction: "Try one more review", AdditionalAttempts: 1}},
		{"plan_status", "status", StatusInput{ID: "stage", WaitSeconds: 0}},
		{"plan_cancel", "cancel", IDInput{ID: "stage"}},
	} {
		result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.input})
		if err != nil || result.IsError || plans.called != tc.method {
			t.Fatalf("%s was not routed: %#v %v %s", tc.name, result, err, plans.called)
		}
		if tc.method != "status" && tc.method != "cancel" {
			want, _ := json.Marshal(tc.input)
			got, _ := json.Marshal(plans.input)
			if string(want) != string(got) {
				t.Fatalf("%s input changed: %s != %s", tc.name, got, want)
			}
		}
		encoded, err = json.Marshal(result.StructuredContent)
		var record planning.Record
		if err != nil || json.Unmarshal(encoded, &record) != nil || record.ID != "stage" || record.Allowance != 3 {
			t.Fatalf("invalid planning result: %s %v", encoded, err)
		}
	}
	for _, wait := range []int{-1, 21} {
		calls := plans.statusCalls
		result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "plan_status", Arguments: StatusInput{ID: "stage", WaitSeconds: wait}})
		if err == nil && !result.IsError {
			t.Fatal("invalid wait accepted", wait)
		}
		if plans.statusCalls != calls {
			t.Fatal("invalid wait reached backend")
		}
	}
	plans.called = ""
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "plan_review", Arguments: map[string]any{"id": "stage", "expected_revision": "bad", "request_id": "request"}})
	if err == nil && !result.IsError || plans.called != "" {
		t.Fatal("invalid schema reached planning backend")
	}
}
